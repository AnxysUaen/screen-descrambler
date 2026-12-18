//go:build windows

package main

import (
	"testing"

	"screen-descrambler/internal/config"
	"screen-descrambler/internal/detect"
	"screen-descrambler/internal/source"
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

func TestVerifySourceCandidateRecordsDetectionRect(t *testing.T) {
	path := `testdata\encrypted.png`
	img, err := source.LoadImage(path)
	if err != nil {
		t.Fatalf("LoadImage: %v", err)
	}
	d := detect.Detection{
		Rect:     detect.Rect{X: 10, Y: 20, W: img.W, H: img.H},
		Score:    9,
		PathMean: 7,
		SeamMean: 65,
	}
	app := &App{cfg: config.Default(), verifyCache: newSourceVerifyCache()}
	cands := []source.Candidate{{Path: path, Via: "title"}}
	for attempt := 0; attempt < 2; attempt++ {
		res, ok := app.trySourceCandidates(cands, d, img.Pixels)
		if !ok {
			t.Fatalf("attempt %d: candidate rejected", attempt)
		}
		if res.detectRect != d.Rect {
			t.Fatalf("attempt %d: detectRect = %+v, want %+v", attempt, res.detectRect, d.Rect)
		}
		if res.detectSig != hashBytes(img.Pixels) {
			t.Fatalf("attempt %d: detectSig mismatch", attempt)
		}
		if res.rect != d.Rect {
			t.Fatalf("attempt %d: overlay rect = %+v, want %+v", attempt, res.rect, d.Rect)
		}
	}
}

func TestPreviewPathFiltersCacheCandidate(t *testing.T) {
	enc, err := source.LoadImage(`testdata\encrypted.png`)
	if err != nil {
		t.Fatalf("LoadImage encrypted: %v", err)
	}
	d := detect.Detection{Rect: detect.Rect{X: 0, Y: 0, W: enc.W, H: enc.H}}
	app := &App{cfg: config.Default(), verifyCache: newSourceVerifyCache()}

	// A thumbnail showing a different picture rejects the candidate without
	// decoding the original file.
	bad := []source.Candidate{{
		Path:        `testdata\encrypted.png`,
		PreviewPath: `testdata\original.png`,
		Via:         "app-cache",
	}}
	if _, ok := app.trySourceCandidates(bad, d, enc.Pixels); ok {
		t.Fatal("candidate with a mismatched preview was accepted")
	}

	good := []source.Candidate{{
		Path:        `testdata\encrypted.png`,
		PreviewPath: `testdata\encrypted.png`,
		Via:         "app-cache",
	}}
	if _, ok := app.trySourceCandidates(good, d, enc.Pixels); !ok {
		t.Fatal("candidate with a matching preview was rejected")
	}
}
