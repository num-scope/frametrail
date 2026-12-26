package library

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestAlbumRoundTrip 验证内容去重、补导和重复归档，模拟原件离线及副本被改写时的回退与冲突处理
func TestAlbumRoundTrip(t *testing.T) {
	s := Store{Root: t.TempDir()}
	folder := t.TempDir()
	source := filepath.Join(folder, "a.png")
	var buf bytes.Buffer
	photo := image.NewRGBA(image.Rect(0, 0, 24, 12))
	photo.Set(2, 2, color.White)
	if err := png.Encode(&buf, photo); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{source, filepath.Join(folder, "copy.png")} {
		if err := os.WriteFile(path, buf.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
	}
	nop := func(Report) {}
	first, err := s.Import(t.Context(), New("活动"), []string{folder}, nop)
	if err != nil || first.Report.Same != 1 || first.Report.Added != 1 {
		t.Fatalf("%+v %v", first, err)
	}
	a, err := s.Load(first.Album.ID)
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.Rescan(t.Context(), a, nop)
	if err != nil || second.Report.Skipped != 2 {
		t.Fatal(second, err)
	}
	if err := os.WriteFile(source, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if a.Items[0].Path() == source {
		t.Fatal("changed file not detected")
	}
	out := t.TempDir()
	for i := 0; i < 2; i++ {
		report, dir, err := a.Archive(t.Context(), out, nop)
		if err != nil || report.Skipped != i || report.Added != 1-i || report.Failed != 0 {
			t.Fatal(report, err)
		}
		files, _ := os.ReadDir(dir)
		if len(files) != 1 {
			t.Fatal(files)
		}
		raw, err := os.ReadFile(filepath.Join(dir, files[0].Name()))
		if err != nil || !bytes.Equal(raw, buf.Bytes()) {
			t.Fatalf("bad copy: %v", err)
		}
		a = a.WithCopies(report.Verified)
	}
	if len(a.Items[0].Files) != 3 {
		t.Fatal("duplicate archive links")
	}
	if err := os.Rename(folder, folder+"-unmounted"); err != nil {
		t.Fatal(err)
	}
	defer os.Rename(folder+"-unmounted", folder)
	actual := a.Items[0].Path()
	rel, err := filepath.Rel(out, actual)
	if err != nil || !filepath.IsLocal(rel) {
		t.Fatal("archive unavailable", actual)
	}
	r, missing, err := a.Audit(t.Context(), nop)
	if err != nil || len(missing) != 0 || r.Skipped != 1 {
		t.Fatalf("audit %v %v %v", r, missing, err)
	}
	if err := os.WriteFile(a.Items[0].Path(), []byte("test conflict"), 0600); err != nil {
		t.Fatal(err)
	}
	r, _, _ = a.Archive(t.Context(), out, nop)
	if r.Failed != 1 {
		t.Fatal("archive must not overwrite conflicts")
	}
	_, missing, _ = a.Audit(t.Context(), nop)
	if len(missing) != 1 {
		t.Fatal("changed copy not identified")
	}
}

// TestCalibration 验证校时使用参照来源的已有偏移，并拒绝在同一来源内分别校时
func TestCalibration(t *testing.T) {
	a := New("现场")
	a.Tracks["a"] = Track{Offset: 6 * time.Second}
	start := time.Now()
	x := Item{Captured: start, Source: "a"}
	y := Item{Captured: start.Add(-20 * time.Second), Source: "b"}
	offset, err := a.OffsetAt(x, y, 1300*time.Millisecond)
	if err != nil || offset != 27300*time.Millisecond {
		t.Fatal(err, offset)
	}
	if _, err = a.OffsetAt(x, x, 0); err == nil {
		t.Fatal("same clock")
	}
}

// TestMultiAngleEvidence 验证相似照片可以推算时差、视频可匹配片段内的照片，修改时间不能作为自动配对依据
func TestMultiAngleEvidence(t *testing.T) {
	a := New("校时")
	a.Tracks["A"] = Track{}
	a.Tracks["B"] = Track{}
	base := time.Unix(1730000000, 0)
	for i, hash := range []uint64{0xF811CAD455EC36D2, 0x5C8D32678CE6B10F, 0xF1F003F20E156BCD, 0x6A448029E190CC54} {
		at := base.Add(time.Duration(i) * time.Minute)
		a.Items = append(a.Items, Item{ID: string(rune('a' + i)), Source: "A", Visual: hash, Captured: at}, Item{ID: string(rune('k' + i)), Source: "B", Visual: hash ^ 1, Captured: at.Add(3700 * time.Second)})
	}
	match, ok := a.EstimateOffset("A", "B")
	if !ok || match.Offset != -3700*time.Second || match.Matches != 4 {
		t.Fatalf("estimate: %+v %v", match, ok)
	}
	a.Tracks["B"] = Track{Offset: match.Offset}
	if other := a.Angles(a.Ordered())["a"]; other != "k" {
		t.Fatal("angle", other)
	}
	for i := range a.Items {
		a.Items[i].Fallback = true
	}
	if _, ok := a.EstimateOffset("A", "B"); ok || len(a.Angles(a.Ordered())) > 0 {
		t.Fatal("unreliable file times matched")
	}
	a.Items = []Item{{ID: "clip", Source: "A", Captured: base, Duration: time.Minute, Movie: true}, {ID: "photo", Source: "B", Captured: base.Add(3730 * time.Second)}}
	if a.Angles(a.Ordered())["photo"] != "clip" {
		t.Fatal("still inside clip not found")
	}
}
