package nfp

import (
	"bytes"
	"math"
	"testing"

	dg "server_nesting_optimizer/internal/domain/geometry"

	"github.com/peterstace/simplefeatures/geom"
)

func TestNFPConverterRetainsOwnedExactCoordinates(t *testing.T) {
	negativeZero := math.Copysign(0, -1)
	points := []dg.Point{{X: negativeZero}, {X: 1}, {Y: 1}, {X: negativeZero}}
	got := toSimpleFeaturesRing(dg.Ring{Points: points})
	points[0].X = 100
	want := geom.NewLineStringXY(negativeZero, 0, 1, 0, 0, 1, negativeZero, 0, negativeZero, 0)
	if !bytes.Equal(got.AsBinary(), want.AsBinary()) {
		t.Fatal("NFP converter changed ring bytes or reused input storage")
	}
}
