package simplefeatures

import (
	"errors"
	"fmt"
	"github.com/peterstace/simplefeatures/geom"
	"math"
	"reflect"
	domaingeometry "server_nesting_optimizer/internal/domain/geometry"
	"server_nesting_optimizer/internal/geometry"
	"testing"
)

// Frozen reference of exactly 644651e's four methods, without sharing the new
// preparation path. Deliberately preserves arithmetic and error wrapping order.
type legacy9BEngine struct{}

func (e *legacy9BEngine) ValidatePolygon(
	polygon domaingeometry.Polygon,
) error {
	if len(polygon.Exterior.Points) == 0 {
		return fmt.Errorf(
			"validate polygon: %w",
			geometry.ErrInvalidPolygon,
		)
	}

	sfPolygon := toSimpleFeaturesPolygon(polygon)

	if sfPolygon.IsEmpty() {
		return fmt.Errorf(
			"validate polygon: %w",
			geometry.ErrInvalidPolygon,
		)
	}

	if err := sfPolygon.Validate(); err != nil {
		return fmt.Errorf(
			"validate polygon: %w",
			errors.Join(
				geometry.ErrInvalidPolygon,
				err,
			),
		)
	}

	return nil
}

func (e *legacy9BEngine) Area(
	polygon domaingeometry.Polygon,
) (float64, error) {
	err := e.ValidatePolygon(polygon)

	if err != nil {
		return 0, fmt.Errorf(
			"calculate polygon area: %w",
			err,
		)
	}

	sfPolygon := toSimpleFeaturesPolygon(polygon)

	return sfPolygon.Area(), nil
}

func (e *legacy9BEngine) Transform(
	polygon domaingeometry.Polygon,
	x float64,
	y float64,
	rotation float64,
) (domaingeometry.Polygon, error) {
	if err := e.ValidatePolygon(polygon); err != nil {
		return domaingeometry.Polygon{}, fmt.Errorf(
			"transform polygon: %w",
			err,
		)
	}

	if math.IsNaN(rotation) || math.IsInf(rotation, 0) ||
		math.IsNaN(x) || math.IsInf(x, 0) ||
		math.IsNaN(y) || math.IsInf(y, 0) {
		return domaingeometry.Polygon{}, fmt.Errorf(
			"transform polygon: %w",
			geometry.ErrInvalidTransform,
		)
	}

	rotation = geometry.NormalizeDegrees(rotation)

	sfPolygon := toSimpleFeaturesPolygon(polygon)

	bboxCenter := sfPolygon.Envelope().Center()
	bboxCenterCoordinates, _ := bboxCenter.Coordinates()

	alpha := rotation * math.Pi / 180
	sinAlpha := math.Sin(alpha)
	cosAlpha := math.Cos(alpha)

	sfTransformedPolygon := sfPolygon.TransformXY(func(xy geom.XY) geom.XY {
		dx := xy.X - bboxCenterCoordinates.X
		dy := xy.Y - bboxCenterCoordinates.Y

		rx := dx*cosAlpha - dy*sinAlpha
		ry := dx*sinAlpha + dy*cosAlpha

		return geom.XY{
			X: rx + x,
			Y: ry + y,
		}
	})

	transformedPolygon := fromSimpleFeaturesPolygon(sfTransformedPolygon)

	if err := e.ValidatePolygon(transformedPolygon); err != nil {
		return domaingeometry.Polygon{}, fmt.Errorf(
			"transform polygon: %w",
			errors.Join(
				geometry.ErrInvalidTransform,
				err,
			),
		)
	}

	return transformedPolygon, nil
}

func (e *legacy9BEngine) Bounds(
	polygon domaingeometry.Polygon,
) (domaingeometry.Bounds, error) {
	if err := e.ValidatePolygon(polygon); err != nil {
		return domaingeometry.Bounds{}, fmt.Errorf(
			"get polygon bounds: %w",
			err,
		)
	}

	sfPolygon := toSimpleFeaturesPolygon(polygon)

	minXY, maxXY, ok := sfPolygon.Envelope().MinMaxXYs()
	if !ok {
		return domaingeometry.Bounds{}, fmt.Errorf(
			"get polygon bounds: %w",
			geometry.ErrInvalidPolygon,
		)
	}

	return domaingeometry.Bounds{
		MinX: minXY.X,
		MinY: minXY.Y,
		MaxX: maxXY.X,
		MaxY: maxXY.Y,
	}, nil
}

// Includes signed zero: reflect.DeepEqual alone considers +0 and -0 equal.
func same9BPolygonBits(a, b domaingeometry.Polygon) bool {
	if !reflect.DeepEqual(a, b) {
		return false
	}
	ar := append([]domaingeometry.Ring{a.Exterior}, a.Holes...)
	br := append([]domaingeometry.Ring{b.Exterior}, b.Holes...)
	for i := range ar {
		for j, p := range ar[i].Points {
			q := br[i].Points[j]
			if math.Float64bits(p.X) != math.Float64bits(q.X) || math.Float64bits(p.Y) != math.Float64bits(q.Y) {
				return false
			}
		}
	}
	return true
}

func TestOptimization9BExactGeometryEquivalence(t *testing.T) {
	rect := func(scale, offset float64) domaingeometry.Polygon {
		return domaingeometry.Polygon{Exterior: domaingeometry.Ring{Points: []domaingeometry.Point{
			{X: offset, Y: offset}, {X: offset + scale, Y: offset}, {X: offset + scale, Y: offset + scale}, {X: offset, Y: offset + scale},
		}}}
	}
	base := rect(10, 0)
	closed := rect(10, 0)
	closed.Exterior.Points = append(closed.Exterior.Points, closed.Exterior.Points[0])
	reverse := rect(10, 0)
	for i, j := 0, 3; i < j; i, j = i+1, j-1 {
		reverse.Exterior.Points[i], reverse.Exterior.Points[j] = reverse.Exterior.Points[j], reverse.Exterior.Points[i]
	}
	hole := rect(10, 0)
	hole.Holes = []domaingeometry.Ring{rect(1, 2).Exterior}
	self := rect(10, 0)
	self.Exterior.Points[1], self.Exterior.Points[2] = self.Exterior.Points[2], self.Exterior.Points[1]
	nan := rect(10, 0)
	nan.Exterior.Points[0].X = math.NaN()
	inf := rect(10, 0)
	inf.Exterior.Points[0].Y = math.Inf(1)
	negzero := rect(10, 0)
	negzero.Exterior.Points[0].X = math.Copysign(0, -1)
	cases := []domaingeometry.Polygon{base, closed, reverse, hole, self, nan, inf, negzero, {}, rect(1e-100, 0), rect(1e10, 1e12), rect(1e-12, 0)}
	sameError := func(t *testing.T, a, b error) {
		t.Helper()
		if fmt.Sprint(a) != fmt.Sprint(b) || errors.Is(a, geometry.ErrInvalidPolygon) != errors.Is(b, geometry.ErrInvalidPolygon) || errors.Is(a, geometry.ErrInvalidTransform) != errors.Is(b, geometry.ErrInvalidTransform) {
			t.Fatalf("error differs: %v / %v", a, b)
		}
	}
	for i, p := range cases {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			t.Parallel()
			e := NewEngine()
			old := &legacy9BEngine{}
			sameError(t, e.ValidatePolygon(p), old.ValidatePolygon(p))
			a, ae := e.Area(p)
			b, be := old.Area(p)
			sameError(t, ae, be)
			if math.Float64bits(a) != math.Float64bits(b) {
				t.Fatal("area bits changed")
			}
			ab, ae := e.Bounds(p)
			bb, be := old.Bounds(p)
			sameError(t, ae, be)
			if !reflect.DeepEqual(ab, bb) {
				t.Fatal("bounds changed")
			}
			for _, tr := range [][3]float64{{0, 0, 0}, {-2, 3, 45}, {12, 23, -90}, {1e20, -1e20, 360}, {0, 0, math.NaN()}, {math.Inf(1), 0, 0}, {math.Copysign(0, -1), 0, 450}} {
				a, ae := e.Transform(p, tr[0], tr[1], tr[2])
				b, be := old.Transform(p, tr[0], tr[1], tr[2])
				sameError(t, ae, be)
				if !same9BPolygonBits(a, b) {
					t.Fatalf("transform differs: %#v / %#v", a, b)
				}
				if len(a.Exterior.Points) > 0 {
					a.Exterior.Points[0].X = 123456
					again, err := e.Transform(p, tr[0], tr[1], tr[2])
					sameError(t, err, be)
					if !same9BPolygonBits(again, b) {
						t.Fatal("returned geometry aliases source or retained state")
					}
				}
			}
		})
	}
}
