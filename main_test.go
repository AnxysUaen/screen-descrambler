//go:build windows

package main

import (
	"testing"

	"screen-descrambler/internal/detect"
)

func TestAspectCompatible(t *testing.T) {
	if !aspectCompatible(1229, 1946, 673, 1066) {
		t.Fatal("matching aspect rejected")
	}
	if !aspectCompatible(240, 160, 244, 162) {
		t.Fatal("small border error rejected")
	}
	if aspectCompatible(1000, 1000, 673, 1066) {
		t.Fatal("mismatched aspect accepted")
	}
	if aspectCompatible(0, 10, 10, 10) {
		t.Fatal("zero dimension accepted")
	}
}

func TestFitRect(t *testing.T) {
	r := detect.Rect{X: 10, Y: 20, W: 200, H: 100}
	got := fitRect(r, 400, 400) // square image inside wide rect
	want := detect.Rect{X: 60, Y: 20, W: 100, H: 100}
	if got != want {
		t.Fatalf("fitRect = %+v, want %+v", got, want)
	}
	got = fitRect(r, 400, 200) // exact aspect
	if got != r {
		t.Fatalf("fitRect(exact) = %+v, want %+v", got, r)
	}
}
