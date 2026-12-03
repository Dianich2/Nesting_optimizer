package integration

import (
	"fmt"
	"slices"
	"strconv"
	"testing"
	"time"

	"server_nesting_optimizer/internal/app/container"
	"server_nesting_optimizer/internal/config"
	"server_nesting_optimizer/internal/repository/postgres"
	"server_nesting_optimizer/internal/usecase/listquery"
	placementcase "server_nesting_optimizer/internal/usecase/placement"
	projectcase "server_nesting_optimizer/internal/usecase/project"
	"server_nesting_optimizer/pkg/apperror"

	"github.com/google/uuid"
)

func TestBulkLayoutOnPostGIS(t *testing.T) {
	for _, size := range []int{1, 100, 500} {
		t.Run(strconv.Itoa(size), func(t *testing.T) {
			f := newNestingFixture(t)
			ctx := t.Context()
			if _, err := f.db.ExecContext(ctx, `UPDATE project_patterns SET geometry=ST_MakeEnvelope(0,0,1,1) WHERE id=1;
			    INSERT INTO placements(project_surface_id,project_pattern_id,x,y,rotation) VALUES(2,1,40,40,0)`); err != nil {
				t.Fatal(err)
			}
			if _, err := f.db.ExecContext(ctx, `INSERT INTO placements(project_surface_id,project_pattern_id,x,y,rotation)
			    SELECT 1,1,2+(i%45)*2,2+(i/45)*2,0 FROM generate_series(0,$1-1) i`, size); err != nil {
				t.Fatal(err)
			}

			deps, err := container.New(f.db, config.Config{})
			if err != nil {
				t.Fatal(err)
			}
			input := placementcase.ListPlacementsInput{UserID: 1, ProjectID: 1, ProjectSurfaceID: 1}
			before, err := deps.ListPlacementsUseCase.Execute(ctx, input)
			if err != nil || len(before.Items) != size || before.LayoutVersion == "" {
				t.Fatalf("layout %d: %v", len(before.Items), err)
			}

			origin := input
			origin.UserID = 2
			_, err = deps.CreatePlacementUseCase.ChangeLayout(ctx, origin, before.LayoutVersion, nil)
			expectCode(t, err, apperror.AppCodeNotFound)

			// Active queue registration shares the project lock and blocks clear.
			q := deps.RunNestingUseCase.EnableBackground(postgres.NewNestingOperationRepository(f.scoped), 1, 1, nil)
			t.Cleanup(q.Stop)
			k := uuid.New()
			if _, err = deps.RunNestingUseCase.Submit(ctx, f.input, k.String()); err != nil {
				t.Fatal(err)
			}
			_, err = deps.CreatePlacementUseCase.ChangeLayout(ctx, input, before.LayoutVersion, nil)
			expectCode(t, err, apperror.AppCodeConflict)
			if ok, err := deps.RunNestingUseCase.CancelOperation(ctx, 1, 1, 1, k.String()); err != nil || !ok {
				t.Fatalf("cancel queue %v %v", ok, err)
			}

			clear, err := deps.CreatePlacementUseCase.ChangeLayout(ctx, input, before.LayoutVersion, nil)
			if err != nil || len(clear.Items) != 0 || clear.LayoutVersion == before.LayoutVersion {
				t.Fatalf("clear: %+v %v", clear, err)
			}
			_, err = deps.CreatePlacementUseCase.ChangeLayout(ctx, input, before.LayoutVersion, nil)
			expectCode(t, err, apperror.AppCodeConflict)
			var revision time.Time
			if err = f.db.Get(&revision, "SELECT updated_at FROM project_patterns WHERE id=1"); err != nil {
				t.Fatal(err)
			}
			poses := make([]placementcase.RestorePose, 0, size)
			for _, item := range before.Items {
				poses = append(poses, placementcase.RestorePose{PatternVersion: revision, CreatePlacementInput: placementcase.CreatePlacementInput{
					UserID: 1, ProjectID: 1, ProjectSurfaceID: 1, ProjectPatternID: item.ProjectPatternID,
					X: item.X, Y: item.Y, Rotation: item.Rotation,
				}})
			}
			bad := append(slices.Clone(poses), poses[0])
			_, err = deps.CreatePlacementUseCase.ChangeLayout(ctx, input, clear.LayoutVersion, bad)
			expectCode(t, err, apperror.AppCodeConflict)
			empty, err := deps.ListPlacementsUseCase.Execute(ctx, input)
			if err != nil || empty.LayoutVersion != clear.LayoutVersion || len(empty.Items) != 0 {
				t.Fatal("partial bulk restore")
			}
			restored, err := deps.CreatePlacementUseCase.ChangeLayout(ctx, input, clear.LayoutVersion, poses)
			if err != nil || len(restored.Items) != size {
				t.Fatalf("restore: %d %v", len(restored.Items), err)
			}
			for n, item := range restored.Items {
				if item.ID == before.Items[n].ID || item.X != before.Items[n].X || item.Y != before.Items[n].Y {
					t.Fatal("restore changed pose or reused ID")
				}
			}
			_, err = deps.CreatePlacementUseCase.ChangeLayout(ctx, input, restored.LayoutVersion, nil)
			if err != nil {
				t.Fatal(err)
			}
			f.counts(t, 1, 1)

		})
	}
}

func TestOwnerScopedLargeCollections(t *testing.T) {
	f := newNestingFixture(t)
	ctx := t.Context()
	if _, err := f.db.ExecContext(ctx, `INSERT INTO projects(id,user_id,name,created_at,updated_at)
	    SELECT 100+i,1,'Серия '||CASE WHEN i%2=0 THEN 'А' ELSE 'Б' END,
	    '2026-01-01'::timestamptz,'2026-01-01'::timestamptz FROM generate_series(1,1000) i;
	    INSERT INTO projects(id,user_id,name) VALUES(9999,2,'Серия А')`); err != nil {
		t.Fatal(err)
	}
	deps, err := container.New(f.db, config.Config{})
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		q     string
		total int64
	}{{"серия", 1000}, {"Серия А", 500}, {"#1100", 1}, {"%", 0}, {"9999", 0}} {
		filter, err := listquery.Parse(test.q, "name")
		if err != nil {
			t.Fatal(err)
		}
		start := projectcase.ListProjectsInput{UserID: 1, Page: 1, PageSize: 20, Query: filter}
		page1, err := deps.ListProjectsUseCase.Execute(ctx, start)
		if err != nil || page1.Total != test.total || int64(len(page1.Items)) != min(20, test.total) {
			t.Fatalf("q=%q total=%d size=%d err=%v", test.q, page1.Total, len(page1.Items), err)
		}
		if test.total > 20 {
			start.Page = 2
			page2, err := deps.ListProjectsUseCase.Execute(ctx, start)
			if err != nil || page2.Total != test.total || len(page2.Items) != 20 ||
				page2.Items[0].Name < page1.Items[19].Name || page2.Items[0].ID >= page1.Items[19].ID {
				t.Fatalf("unstable page: %+v %v", page2, err)
			}
		}
	}
	for _, size := range []int{20, 100, 500, 1000} {
		q := fmt.Sprintf("SELECT count(*) FROM (SELECT id FROM projects WHERE user_id=1 AND id>100 ORDER BY id LIMIT %d) p", size)
		var count int
		if err := f.db.GetContext(ctx, &count, q); err != nil || count != size {
			t.Fatalf("fixture size: %d %v", count, err)
		}
	}
}

func TestRunQualityScopeAndCompaction(t *testing.T) {
	f := newNestingFixture(t)
	ctx := t.Context()
	close(f.gate.release)
	if _, err := f.db.ExecContext(ctx, `INSERT INTO placements(project_surface_id,project_pattern_id,x,y,rotation)
	    VALUES(1,1,80,80,0)`); err != nil {
		t.Fatal(err)
	}
	keep := f.input
	keep.KeepExisting = true
	key := uuid.New()
	output, err := f.uc.ExecuteWithKey(ctx, keep, key.String())
	if err != nil || output.Quality == nil || output.Metrics.PlacedArea != 100 || len(output.Placements) != 1 {
		t.Fatalf("new placement quality: %+v %v", output, err)
	}
	f.counts(t, 2, 1)
	if output.Quality.UsedWidth >= 80 || output.Quality.UsedHeight >= 80 {
		t.Fatal("run quality included the old obstacle")
	}
	second, err := f.uc.Execute(ctx, keep)
	if err != nil || second.Quality == nil || second.Quality.ComparisonFingerprint == output.Quality.ComparisonFingerprint {
		t.Fatal("keep-existing comparison ignored the changed obstacles")
	}
	if _, err = f.db.ExecContext(ctx, `UPDATE nesting_operations SET finished_at=clock_timestamp()-interval '40 days' WHERE operation_key=$1`, key); err != nil {
		t.Fatal(err)
	}
	repo := postgres.NewNestingOperationRepository(f.scoped)
	if count, err := repo.CompactBatch(ctx, 10, 720*time.Hour); err != nil || count != 1 {
		t.Fatalf("compaction count=%d err=%v", count, err)
	}
	_, err = f.uc.ExecuteWithKey(ctx, keep, key.String())
	expectCode(t, err, apperror.AppCodeResultExpired)
	status, err := f.uc.GetCancellationStatus(ctx, 1, 1, 1, key.String())
	if err != nil || !status.ResultExpired || status.Status != "completed" || status.Phase != "completed" {
		t.Fatalf("terminal metadata lost: %+v %v", status, err)
	}
	history, _, err := f.uc.ListHistory(ctx, 1, 1, 1, 1, 20)
	if err != nil || len(history) != 2 || history[1].Quality == nil ||
		history[1].Quality.ComparisonFingerprint != output.Quality.ComparisonFingerprint {
		t.Fatal("compaction removed comparison data")
	}
}
