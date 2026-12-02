package simplefeatures

import (
	"bytes"
	"fmt"
	"math"
	"reflect"
	"testing"

	dg "server_nesting_optimizer/internal/domain/geometry"

	"github.com/peterstace/simplefeatures/geom"
)

func TestRingSequenceRetainsOwnedExactCoordinates(t *testing.T) {
	first := dg.Point{X: math.Copysign(0, -1), Y: 0}
	invalid := dg.Point{X: math.Float64frombits(0x7ff8000000000042), Y: math.Inf(-1)}
	cases := []struct {
		name   string
		points []dg.Point
	}{
		{"nil", nil},
		{"empty", []dg.Point{}},
		{"open", []dg.Point{first, {X: 2}, {Y: 3}}},
		{"already closed", []dg.Point{first, {X: 2}, {Y: 3}, first}},
		{"invalid values", []dg.Point{invalid, {X: 2}, {Y: 3}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// The prior converter always adds the first point, even when
			// the input is closed. Freeze that behavior and its bit pattern.
			wantCoords := make([]float64, 0, (len(tc.points)+1)*2)
			for _, p := range tc.points {
				wantCoords = append(wantCoords, p.X, p.Y)
			}
			if len(tc.points) > 0 {
				wantCoords = append(wantCoords, tc.points[0].X, tc.points[0].Y)
			}
			want := geom.NewLineStringXY(wantCoords...)
			got := toSimpleFeaturesRing(dg.Ring{Points: tc.points})
			if len(tc.points) > 0 {
				tc.points[0] = dg.Point{X: 100, Y: 100}
			} else if !reflect.DeepEqual(got, geom.LineString{}) {
				t.Fatal("empty sequence must match the zero value")
			}
			if !bytes.Equal(got.AsBinary(), want.AsBinary()) || fmt.Sprint(got.Validate()) != fmt.Sprint(want.Validate()) {
				t.Fatal("ring encoding or validation changed")
			}
		})
	}
}
