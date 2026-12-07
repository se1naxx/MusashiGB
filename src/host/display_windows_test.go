//go:build windows

package main

import "testing"

// SGB crop (0.8.7 fix15): an SGB frame is 256x224 with the 160x144
// game window at offset (48,40). Crop only when the border is empty
// (effective size 160x144); a transferred border keeps the full frame.
func TestSgbCrop(t *testing.T) {
	sx, sy, crop := sgbCrop(256, 224, 160, 144)
	if !crop || sx != 48 || sy != 40 {
		t.Errorf("sgbCrop(256,224,160,144) = (%d,%d,%v), want (48,40,true)", sx, sy, crop)
	}
	if _, _, crop := sgbCrop(256, 224, 256, 224); crop {
		t.Errorf("sgbCrop(256,224,256,224) = crop true, want false (real border)")
	}
	if _, _, crop := sgbCrop(160, 144, 160, 144); crop {
		t.Errorf("sgbCrop(160,144,160,144) = crop true, want false (DMG/CGB)")
	}
	if _, _, crop := sgbCrop(256, 224, 160, 224); crop {
		t.Errorf("sgbCrop(256,224,160,224) = crop true, want false (not a 160x144 crop)")
	}
}
