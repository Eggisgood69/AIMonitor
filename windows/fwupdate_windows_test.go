package main

import "testing"

func TestBundledFirmwareChip(t *testing.T) {
	for hw, img := range fwImages {
		want := map[string]int{"c3": chipC3, "s3a175": chipS3}[hw]
		if imageChip(img) != want {
			t.Fatalf("bundled firmware for %s is for chip %d", hw, imageChip(img))
		}
	}
}
