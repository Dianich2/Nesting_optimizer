package integration

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"
	dg "server_nesting_optimizer/internal/domain/geometry"
	sf "server_nesting_optimizer/internal/geometry/simplefeatures"
	opt "server_nesting_optimizer/internal/nesting"
)

// Independently reconstructs each placement from ORIGINAL coordinates in SQL.
// This complements, rather than replaces, the existing Go-formed topology oracle.
func independent9BTransform(ctx context.Context, db *sqlx.DB, source, formed, surface dg.Polygon, p opt.Placement) (bool, error) {
	codec := sf.NewCodec()
	src, err := codec.EncodeWKB(source)
	if err != nil {
		return false, err
	}
	actual, err := codec.EncodeWKB(formed)
	if err != nil {
		return false, err
	}
	sheet, err := codec.EncodeWKB(surface)
	if err != nil {
		return false, err
	}
	var valid bool
	err = db.GetContext(ctx, &valid, `WITH source AS(SELECT ST_GeomFromWKB($1) g), centered AS(SELECT ST_Translate(g,-((ST_XMin(g)+ST_XMax(g))*0.5),-((ST_YMin(g)+ST_YMax(g))*0.5)) g FROM source), placed AS(SELECT ST_Translate(ST_Rotate(g,radians($4)), $2,$3) g FROM centered) SELECT ST_IsValid(g) AND ST_Equals(g,ST_GeomFromWKB($5)) AND ST_CoveredBy(g,ST_GeomFromWKB($6)) FROM placed`, src, p.X, p.Y, p.Rotation, actual, sheet)
	return valid, err
}
func TestOptimization9BIndependentTransforms(t *testing.T) {
	path := os.Getenv("NESTING_9B_CORPUS")
	if path == "" {
		t.Skip("explicit isolated 9B corpus")
	}
	db := newTestSchema(t)
	applyAllMigrations(t, db)
	ctx, cancel := context.WithTimeout(t.Context(), 180*time.Second)
	defer cancel()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 65536), 16<<20)
	cases, checked := 0, 0
	for scanner.Scan() {
		var row struct {
			RunID, Name, Algorithm string
			Problem                opt.Problem
			Result                 opt.Result
			Formed                 []dg.Polygon
		}
		if err = json.Unmarshal(scanner.Bytes(), &row); err != nil {
			t.Fatal(err)
		}
		if len(row.Formed) != len(row.Result.Placements) {
			t.Fatal("incomplete corpus")
		}
		for i, placement := range row.Result.Placements {
			var source dg.Polygon
			found := false
			for _, it := range row.Problem.Patterns {
				if it.PatternID == placement.PatternID {
					source = it.Geometry
					found = true
				}
			}
			if !found {
				t.Fatal("unknown source pattern")
			}
			valid, e := independent9BTransform(ctx, db, source, row.Formed[i], row.Problem.Surface, placement)
			if e != nil || !valid {
				t.Fatalf("independent transform: row=%d run=%s case=%s algorithm=%s placement=%d err=%v", cases, row.RunID, row.Name, row.Algorithm, i, e)
			}
			checked++
		}
		cases++
	}
	if err = scanner.Err(); err != nil {
		t.Fatal(err)
	}
	if cases == 0 {
		t.Fatal("empty corpus")
	}
	rect := func(x float64) dg.Polygon {
		return dg.Polygon{Exterior: dg.Ring{Points: []dg.Point{{X: x, Y: 0}, {X: x + 10, Y: 0}, {X: x + 10, Y: 10}, {X: x, Y: 10}}}}
	}
	placement := opt.Placement{PatternID: 1, X: 5, Y: 5}
	for _, tc := range []struct {
		name            string
		formed, surface dg.Polygon
		want            bool
	}{{"valid", rect(0), rect(0), true}, {"corrupt translation", rect(1), rect(0), false}, {"outside", rect(0), rect(20), false}} {
		valid, e := independent9BTransform(ctx, db, rect(0), tc.formed, tc.surface, placement)
		if e != nil || valid != tc.want {
			t.Fatalf("negative control %s: %v %v", tc.name, valid, e)
		}
	}
	t.Logf("INDEPENDENT_9B_TRANSFORMS cases=%d placements=%d", cases, checked)
}
