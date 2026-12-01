package integration

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"github.com/lib/pq"
	"golang.org/x/crypto/bcrypt"
	"net/url"
	"os"
	dg "server_nesting_optimizer/internal/domain/geometry"
	"server_nesting_optimizer/internal/geometry/simplefeatures"
	optimizer "server_nesting_optimizer/internal/nesting"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"server_nesting_optimizer/internal/maintenance"
	"server_nesting_optimizer/internal/repository/postgres"
	"server_nesting_optimizer/pkg/apperror"
)

type baselineBatchRepository struct {
	maintenance.Repository
	mu      sync.Mutex
	samples []map[string]any
}

func (r *baselineBatchRepository) sample(kind string, begin time.Time, n int, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.samples = append(r.samples, map[string]any{"kind": kind, "rows": n, "duration_ms": float64(time.Since(begin).Nanoseconds()) / 1e6, "error": err != nil})
}
func (r *baselineBatchRepository) ExpireBatch(ctx context.Context, n int) (int, error) {
	start := time.Now()
	count, err := r.Repository.ExpireBatch(ctx, n)
	r.sample("expiry", start, count, err)
	return count, err
}
func (r *baselineBatchRepository) CompactBatch(ctx context.Context, n int, retention time.Duration) (int, error) {
	start := time.Now()
	count, err := r.Repository.CompactBatch(ctx, n, retention)
	r.sample("compaction", start, count, err)
	return count, err
}

// Infrastructure experiment: the existing gated fixture delegates to Baseline,
// but it is NOT a native optimizer throughput benchmark.
func TestPerformanceBaselineMaintenance(t *testing.T) {
	if os.Getenv("NESTING_BASELINE") != "1" {
		t.Skip("explicit isolated maintenance baseline")
	}
	for _, enabled := range []bool{false, true} {
		t.Run(map[bool]string{false: "disabled", true: "enabled"}[enabled], func(t *testing.T) {
			f := newNestingFixture(t)
			f.db.SetMaxOpenConns(8)
			f.db.SetMaxIdleConns(4)
			close(f.gate.release)
			ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
			defer cancel()
			var receipt uuid.UUID
			for i := 0; i < 200; i++ {
				key := uuid.New()
				if i == 0 {
					receipt = key
				}
				if _, err := f.uc.ExecuteWithKey(ctx, f.input, key.String()); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := f.db.Exec(`UPDATE nesting_operations SET finished_at=clock_timestamp()-interval '31 days',response=jsonb_set(response,'{SyntheticPayload}',to_jsonb(repeat('X',65536))); UPDATE nesting_runs r SET started_at=o.finished_at-interval '1 second',created_at=o.finished_at-interval '1 second',finished_at=o.finished_at FROM nesting_operations o WHERE o.project_surface_id=r.project_surface_id AND o.operation_key=r.operation_key`); err != nil {
				t.Fatal(err)
			}
			repo := postgres.NewNestingOperationRepository(f.scoped)
			for i := 0; i < 20; i++ {
				reserveMaintenance(t, f, repo, time.Now().Add(-time.Hour), false)
			}
			sizes := func() map[string]int64 {
				row := map[string]int64{}
				for k, q := range map[string]string{"logical_json_bytes": "SELECT sum(octet_length(response::text)) FROM nesting_operations", "stored_json_bytes": "SELECT sum(pg_column_size(response)) FROM nesting_operations", "relation_bytes": "SELECT pg_total_relation_size('nesting_operations')", "index_bytes": "SELECT pg_indexes_size('nesting_operations')"} {
					var n int64
					requireProcessGet(t, f.db, &n, q)
					row[k] = n
				}
				return row
			}
			var schema string
			requireProcessGet(t, f.db, &schema, "SELECT current_schema()")
			before := sizes()
			checksum := func(table, filter string) string {
				var hash string
				requireProcessGet(t, f.db, &hash, "SELECT md5(coalesce(string_agg(to_jsonb(r)::text,',' ORDER BY id),'')) FROM "+table+" r "+filter)
				return hash
			}
			historyHash, placementHash := checksum("nesting_runs", "WHERE status='completed'"), checksum("placements", "")
			tracked := &baselineBatchRepository{Repository: repo}
			w := maintenance.New(tracked, maintenance.Options{Enabled: enabled, ExpiryInterval: 15 * time.Second, CleanupInterval: time.Hour, Retention: 720 * time.Hour, BatchSize: 100, QueryTimeout: 5 * time.Second}, nil, nil)
			w.Start()
			defer w.Stop()
			began := time.Now()
			reads := make([]float64, 0, 1000)
			// Reads that do not opportunistically finalize leases isolate worker cost.
			for i := 0; i < 1000; i++ {
				start := time.Now()
				var count int
				requireProcessGet(t, f.db, &count, "SELECT count(*) FROM placements WHERE project_surface_id=1")
				if count != 1 {
					t.Fatal("partial layout")
				}
				reads = append(reads, float64(time.Since(start).Nanoseconds())/1e6)
			}
			if enabled {
				processEventually(t, func() bool {
					var n int
					requireProcessGet(t, f.db, &n, "SELECT count(*) FROM nesting_operations WHERE result_purged_at IS NOT NULL")
					return n == 200
				})
			}
			w.Stop()
			var expired, purged int
			requireProcessGet(t, f.db, &expired, "SELECT count(*) FROM nesting_operations WHERE state='failed'")
			requireProcessGet(t, f.db, &purged, "SELECT count(*) FROM nesting_operations WHERE result_purged_at IS NOT NULL")
			if enabled && (expired != 20 || purged != 200) {
				t.Fatal("worker backlog did not drain")
			}
			if !enabled && (expired != 0 || purged != 0) {
				t.Fatal("disabled worker changed backlog")
			}
			if enabled {
				assertMaintenanceLinks(t, f)
			}
			if checksum("nesting_runs", "WHERE status='completed'") != historyHash || checksum("placements", "") != placementHash {
				t.Fatal("compaction changed history or placements")
			}
			row := map[string]any{"schema": schema, "enabled": enabled, "fixture": "gated infrastructure, 200 saves + 20 expired leases; compressible synthetic 64KiB payload", "before": before, "after": sizes(), "expired": expired, "purged": purged, "batches": tracked.samples, "read_sql_ms": reads, "elapsed_ms": float64(time.Since(began).Nanoseconds()) / 1e6, "pool": f.db.Stats()}
			b, err := json.Marshal(row)
			if err != nil {
				t.Fatal(err)
			}
			t.Log("MAINTENANCE_BASELINE " + string(b))
			if enabled {
				_, e := f.uc.GetOperation(ctx, 1, 1, 1, receipt.String())
				expectCode(t, e, apperror.AppCodeResultExpired)
				_, e = f.uc.ExecuteWithKey(ctx, f.input, receipt.String())
				expectCode(t, e, apperror.AppCodeResultExpired)
				different := f.input
				different.KeepExisting = !different.KeepExisting
				_, e = f.uc.ExecuteWithKey(ctx, different, receipt.String())
				expectCode(t, e, apperror.AppCodeConflict)
				if f.gate.calls.Load() != 200 {
					t.Fatal("purged UUID recomputed")
				}
			}
			if !enabled {
				count, e := repo.ExpireBatch(ctx, 100)
				if e != nil || count != 20 {
					t.Fatal("disabled-series post-measurement expiry", e)
				}
				assertMaintenanceLinks(t, f)
			}
			var running int
			requireProcessGet(t, f.db, &running, "SELECT count(*) FROM nesting_operations WHERE state='running'")
			if running != 0 {
				t.Fatal("post-experiment drain")
			}

		})
	}
}

// Independent PostGIS oracle for the variable-size, explicitly manifested
// baseline corpus. It does not relax the existing 500-case invariant corpus gate.
func TestPerformanceBaselineOracle(t *testing.T) {
	path := os.Getenv("NESTING_BASELINE_CORPUS")
	if os.Getenv("NESTING_BASELINE") != "1" || path == "" {
		t.Skip("explicit baseline corpus")
	}
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	db := newTestSchema(t)
	applyAllMigrations(t, db)
	codec := simplefeatures.NewCodec()
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 65536), 16<<20)
	cases, polygons := 0, 0
	ctx, cancel := context.WithTimeout(t.Context(), 180*time.Second)
	defer cancel()
	for scanner.Scan() {
		var row struct {
			Name      string
			Algorithm string
			Problem   optimizer.Problem
			Result    optimizer.Result
			Formed    []dg.Polygon
		}
		if err = json.Unmarshal(scanner.Bytes(), &row); err != nil {
			t.Fatal(err)
		}
		if len(row.Formed) != len(row.Result.Placements) {
			t.Fatal("incomplete actual geometry")
		}
		surface, e := codec.EncodeWKB(row.Problem.Surface)
		if e != nil {
			t.Fatal(e)
		}
		all := make([][]byte, 0, len(row.Formed)+len(row.Problem.Obstacles))
		for _, p := range append(row.Formed, row.Problem.Obstacles...) {
			w, e := codec.EncodeWKB(p)
			if e != nil {
				t.Fatal(e)
			}
			all = append(all, w)
		}
		var valid bool
		err = db.GetContext(ctx, &valid, `WITH g AS (SELECT row_number() OVER () n,ST_GeomFromWKB(w) geom FROM unnest($1::bytea[]) w)
 SELECT ST_IsValid(ST_GeomFromWKB($2)) AND NOT EXISTS(SELECT 1 FROM g WHERE n<=$3 AND (NOT ST_IsValid(geom) OR NOT ST_CoveredBy(geom,ST_GeomFromWKB($2))))
 AND NOT EXISTS(SELECT 1 FROM g a JOIN g b ON a.n<b.n WHERE a.n<=$3 AND ST_Relate(a.geom,b.geom,'2********'))`, pq.Array(all), surface, len(row.Formed))
		if err != nil || !valid {
			t.Fatalf("PostGIS oracle %s/%s: %v", row.Name, row.Algorithm, err)
		}
		cases++
		polygons += len(row.Formed)
	}
	if err = scanner.Err(); err != nil {
		t.Fatal(err)
	}
	if cases == 0 {
		t.Fatal("empty manifested baseline corpus")
	}
	var outside, identical, touching bool
	if err = db.QueryRowContext(ctx, `SELECT ST_CoveredBy(ST_MakeEnvelope(20,20,21,21),ST_MakeEnvelope(0,0,10,10)), ST_Relate(ST_MakeEnvelope(0,0,1,1),ST_MakeEnvelope(0,0,1,1),'2********'), ST_Relate(ST_MakeEnvelope(0,0,1,1),ST_MakeEnvelope(1,0,2,1),'2********')`).Scan(&outside, &identical, &touching); err != nil || outside || !identical || touching {
		t.Fatal("independent oracle negative/touch controls", err)
	}
	t.Logf("BASELINE_ORACLE cases=%d polygons=%d", cases, polygons)
}

// Native HTTP latency with the same worker defaults, in a labelled test API.
// Gated optimizer is used exclusively to prepare the old terminal backlog.
func TestPerformanceBaselineMaintenanceHTTP(t *testing.T) {
	if os.Getenv("NESTING_BASELINE") != "1" {
		t.Skip("explicit isolated worker HTTP baseline")
	}
	for _, enabled := range []bool{false, true} {
		t.Run(map[bool]string{false: "disabled", true: "enabled"}[enabled], func(t *testing.T) {
			f := newNestingFixture(t)
			close(f.gate.release)
			f.db.SetMaxOpenConns(8)
			f.db.SetMaxIdleConns(4)
			ctx, cancel := context.WithTimeout(t.Context(), 120*time.Second)
			defer cancel()
			var first string
			for i := 0; i < 500; i++ {
				key := uuid.NewString()
				if i == 0 {
					first = key
				}
				if _, e := f.uc.ExecuteWithKey(ctx, f.input, key); e != nil {
					t.Fatal(e)
				}
			}
			if _, e := f.db.Exec(`UPDATE nesting_operations SET finished_at=clock_timestamp()-interval '31 days',response=jsonb_set(response,'{SyntheticPayload}',to_jsonb(repeat('X',65536))); UPDATE nesting_runs r SET started_at=o.finished_at-interval '1 second',finished_at=o.finished_at,created_at=o.finished_at FROM nesting_operations o WHERE o.project_surface_id=r.project_surface_id AND o.operation_key=r.operation_key; INSERT INTO project_surfaces(id,project_id,name,geometry) SELECT n,1,'worker-http',geometry FROM project_surfaces CROSS JOIN generate_series(3,4)n WHERE id=1`); e != nil {
				t.Fatal(e)
			}
			hash, e := bcrypt.GenerateFromPassword([]byte("baseline-worker-password"), 4)
			if e != nil {
				t.Fatal(e)
			}
			if _, e = f.db.Exec("UPDATE users SET password_hash=$1", string(hash)); e != nil {
				t.Fatal(e)
			}
			var schema string
			requireProcessGet(t, f.db, &schema, "SELECT current_schema()")
			dsn, e := url.Parse(os.Getenv("NESTING_TEST_DSN"))
			if e != nil {
				t.Fatal(e)
			}
			q := dsn.Query()
			q.Set("search_path", schema+",public")
			dsn.RawQuery = q.Encode()
			t.Setenv("NESTING_BASELINE_WORKER", map[bool]string{false: "0", true: "1"}[enabled])
			api := startProcess(t, dsn.String(), true)
			defer api.stop(false)
			login := processRequest(api.base, "", "POST", "/auth/login", "", `{"identifier":"owner","password":"baseline-worker-password"}`)
			requireProcessStatus(t, login, 200)
			token := login.body["access_token"].(string)
			body := `{"algorithm":"baseline","patterns":[{"project_pattern_id":1,"quantity":1}],"allowed_rotations":[0],"keep_existing":false}`
			fresh := uuid.NewString()
			requireProcessStatus(t, processRequest(api.base, token, "POST", "/projects/1/surfaces/1/nesting", fresh, body), 200)
			before := processRequest(api.control, "", "GET", "/stats", "", "")
			requireProcessStatus(t, before, 200)
			samples := make([]loadSample, 0, 1000)
			var mu sync.Mutex
			var wg sync.WaitGroup
			started := time.Now()
			requireProcessStatus(t, processRequest(api.control, "", "POST", "/baseline-worker-start", "", ""), 204)
			for client := 0; client < 4; client++ {
				wg.Add(1)
				go func(client int) {
					defer wg.Done()
					base := fmt.Sprintf("/projects/1/surfaces/%d", client+1)
					for i := 0; i < 250; i++ {
						method, path, key, payload := "GET", base+"/placements", "", ""
						if i%10 == 0 {
							method, path, key, payload = "POST", base+"/nesting", uuid.NewString(), body
						} else if i%3 == 0 {
							path = base + "/nesting/history"
						} else if i%3 == 1 {
							path = "/projects/1/surfaces/1/nesting/operations/" + fresh
						}
						sample, _ := loadCall(api.base, token, method, path, key, payload)
						mu.Lock()
						samples = append(samples, sample)
						mu.Unlock()
						if sample.Error || sample.Status != 200 {
							t.Errorf("worker HTTP status=%d network=%v", sample.Status, sample.Error)
							return
						}
					}
				}(client)
			}
			wg.Wait()
			elapsed := time.Since(started)
			if enabled {
				processEventually(t, func() bool {
					var n int
					requireProcessGet(t, f.db, &n, "SELECT count(*) FROM nesting_operations WHERE result_purged_at IS NOT NULL")
					return n == 500
				})
			}
			after := processRequest(api.control, "", "GET", "/stats", "", "")
			requireProcessStatus(t, after, 200)
			old := processRequest(api.base, token, "GET", "/projects/1/surfaces/1/nesting/operations/"+first, "", "")
			requireProcessStatus(t, old, map[bool]int{false: 200, true: 410}[enabled])
			changed := strings.Replace(body, `"quantity":1`, `"quantity":2`, 1)
			requireProcessStatus(t, processRequest(api.base, token, "POST", "/projects/1/surfaces/1/nesting", first, changed), 409)
			var running int
			requireProcessGet(t, f.db, &running, "SELECT count(*) FROM nesting_operations WHERE state='running'")
			if running != 0 || len(samples) != 1000 {
				t.Fatal("worker HTTP drain/sample count")
			}
			f.counts(t, 4, 601)
			assertMaintenanceLinks(t, f)
			row := map[string]any{"enabled": enabled, "schema": schema, "native_http": true, "backlog_fixture": "500 gated saved results, artificially 31 days old, compressible 64KiB payload", "clients": 4, "elapsed_ms": float64(elapsed.Nanoseconds()) / 1e6, "samples": samples, "before": before.body, "after": after.body}
			b, e := json.Marshal(row)
			if e != nil {
				t.Fatal(e)
			}
			t.Log("MAINTENANCE_HTTP_BASELINE " + string(b))
		})
	}
}
