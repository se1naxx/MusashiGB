//go:build windows

package main

import "testing"

// Link split (0.8.7 fix23): the divider sits in the 8px gap between
// the two screens (ax1+aw1 == divX, divX+8 == ax2), never inside the
// 1P screen. The reported screenshot was cw=1511 with the sidebar
// visible (gx=220): the divider was painted at x=641 (half) instead
// of x=861 (gx+half), cutting through the 1P screen while the two
// screens met at the true center with no separation.
func TestLinkSplit(t *testing.T) {
	ax1, aw1, ax2, aw2, divX := linkSplit(1511, 220)
	if ax1 != 220 || aw1 != 641 || ax2 != 869 || aw2 != 642 || divX != 861 {
		t.Errorf("linkSplit(1511,220) = (%d,%d,%d,%d,%d), want (220,641,869,642,861)", ax1, aw1, ax2, aw2, divX)
	}
	if ax1+aw1 != divX || divX+8 != ax2 {
		t.Errorf("linkSplit(1511,220): divider %d is not the gap between 1P (%d+%d) and 2P (%d)", divX, ax1, aw1, ax2)
	}
	// sidebar hidden: gx=0, the divider is at half as before
	ax1, aw1, ax2, aw2, divX = linkSplit(1288, 0)
	if ax1 != 0 || aw1 != 640 || ax2 != 648 || aw2 != 640 || divX != 640 {
		t.Errorf("linkSplit(1288,0) = (%d,%d,%d,%d,%d), want (0,640,648,640,640)", ax1, aw1, ax2, aw2, divX)
	}
	if ax1+aw1 != divX || divX+8 != ax2 {
		t.Errorf("linkSplit(1288,0): divider %d is not the gap between 1P (%d+%d) and 2P (%d)", divX, ax1, aw1, ax2)
	}
}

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
