package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	lib "github.com/num-scope/frametrail/internal/library"
)

// TestTimelineWorkflow 通过界面验证拖放导入、筛选翻图、照片校时和补导，再重开相册核对声音校时结果
func TestTimelineWorkflow(t *testing.T) {
	// 与桌面事件循环保持一致，原生播放器的创建和清理都在同一系统线程执行
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	s := lib.Store{Root: t.TempDir()}
	a, err := startup(s)
	if err != nil {
		t.Fatal(err)
	}
	tt := ui.NewTester(a.view, 975, 655)
	defer tt.Close()
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatalf("click %q: %v / %v", label, err, tt.Texts())
		}
		tt.Advance(time.Second)
	}
	until := func(ok func() bool) {
		t.Helper()
		until := time.Now().Add(8 * time.Second)
		for !ok() && time.Now().Before(until) {
			time.Sleep(10 * time.Millisecond)
			tt.Advance(30 * time.Millisecond)
		}
		if !ok() {
			t.Fatalf("timed out: %v", tt.Texts())
		}
		tt.Advance(time.Second)
	}
	drop := func(folder, first, second string) {
		t.Helper()
		if !tt.DropFiles(ui.Point{X: 550, Y: 350}, filepath.Join("testdata", folder, first), filepath.Join("testdata", folder, second)) {
			t.Fatal("drop rejected")
		}
	}
	drop("photos", "相机 A", "相机 B")
	until(func() bool { return a.cancel == nil })
	if v := len(a.current.Peek().sorted); v != 12 {
		t.Fatal(v, tt.Texts())
	}
	tt.Key(ui.Cmd, ui.KeyF)
	tt.Type("相机 A")
	tt.Advance(time.Second)
	if a.search.Peek() != "相机 A" {
		t.Fatal("search shortcut")
	}
	click("预览 1.jpg")
	tt.Key(0, ui.KeyRight)
	tt.Advance(time.Second)
	if !tt.HasText("2.jpg") || len(a.dialog.Peek().frames) != 6 {
		t.Fatal(tt.Texts())
	}
	click("关闭")
	tt.Key(ui.Cmd, ui.KeyF)
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Key(0, ui.KeyBackspace)
	tt.Advance(time.Second)
	click("校时 相机 B")
	click("估算时差")
	until(func() bool { return tt.HasText("找到 6 对") })
	click("取消")
	click("核对时差")
	if !tt.HasText("提前 5 分钟 12 秒") {
		t.Fatal(tt.Texts())
	}
	click("应用校正")
	if len(a.current.Peek().angles) != 12 || len(a.current.Peek().pairs) != 6 {
		t.Fatal("paired images missing")
	}
	click("逐组对照")
	click("下一项")
	if !tt.HasText("2 / 6") {
		t.Fatal(tt.Texts())
	}
	click("关闭")
	click("对照相近视角 1.jpg")
	if !tt.HasText("双视角") {
		t.Fatal(tt.Texts())
	}
	click("关闭")
	click("管理来源")
	click("扫描新增文件")
	until(func() bool { return a.cancel == nil })
	current := a.current.Peek().album
	track := current.Tracks[current.Sources()[1]]
	if len(current.Items) != 12 || track.Offset != -312*time.Second {
		t.Fatal(len(current.Items), track)
	}
	if !tt.HasText("跳过 12 项") {
		t.Fatal(tt.Texts())
	}
	click("新建相册")
	tt.Type("双机位")
	click("创建")
	drop("clips", "East", "West")
	until(func() bool { return a.cancel == nil })
	if a.current.Peek().videos != 2 {
		t.Fatal(tt.Texts())
	}
	click("选择 East.mp4")
	click("选择 West.mp4")
	click("并排查看")
	click("按声音对齐")
	until(func() bool { return tt.HasText("声音相关度") })
	click("校正 B 来源的 1 项")
	loaded, err := startup(s)
	if err != nil {
		t.Fatal(err)
	}
	album := loaded.current.Peek().album
	offset := album.Tracks[album.Sources()[1]].Offset
	if (offset - 1320*time.Millisecond).Abs() > 20*time.Millisecond {
		t.Fatal("audio lag", offset)
	}
}

// TestOrganizeFolder 用不带拍摄时间的照片验证按日预览、手动对照、去重整理和再次保存
func TestOrganizeFolder(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	folder, out := t.TempDir(), t.TempDir()
	img := image.NewRGBA(image.Rect(0, 0, 32, 24))
	var buf bytes.Buffer
	for i, name := range []string{"a.png", "b.png", "c.png", "copy.png"} {
		if i < 3 {
			img.Set(i, i, color.White)
			buf.Reset()
			if err := png.Encode(&buf, img); err != nil {
				t.Fatal(err)
			}
		}
		path := filepath.Join(folder, name)
		if err := os.WriteFile(path, buf.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
		when := time.Date(2026, 5, 15+i, 12, 30, 0, 0, time.Local)
		if err := os.Chtimes(path, when, when); err != nil {
			t.Fatal(err)
		}
	}
	a, err := startup(lib.Store{Root: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	var c *ui.Context
	tt := ui.NewTester(func() { c = ui.Current(); a.view() }, 975, 655)
	defer tt.Close()
	wait := func() {
		t.Helper()
		tt.Advance(time.Second)
		deadline := time.Now().Add(8 * time.Second)
		for a.cancel != nil && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
			tt.Advance(30 * time.Millisecond)
		}
		tt.Advance(time.Second)
		if a.cancel != nil {
			t.Fatal(tt.Texts())
		}
	}
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err, tt.Texts())
		}
		tt.Advance(time.Second)
	}
	tt.DropFiles(ui.Point{X: 520, Y: 300}, folder)
	wait()
	if !tt.HasText("3 个文件夹") || !tt.HasText("文件修改时间") || tt.HasExactText("多视角") {
		t.Fatal(tt.Texts())
	}
	click("对比照片")
	click("预览 a.png")
	click("预览 b.png")
	if !tt.HasText("并排对照") || tt.HasText("时差") {
		t.Fatal(tt.Texts())
	}
	click("关闭")
	click("清除选择")
	for i := range 2 {
		if i == 0 {
			click("预览整理结果")
		} else {
			click("导出")
			click("按日期整理")
		}
		if !tt.HasText("2026-05-15") || !tt.HasText("2026-05-17") || tt.HasText("2026-05-18") {
			t.Fatal(tt.Texts())
		}
		// 系统目录选择器由用户操作，测试直接传递独立的临时目录
		c.Post(func() { a.run("整理", nil, out) })
		wait()
		if !tt.HasText("副本已保存") || !tt.HasText([]string{"新复制 3 项", "已存在 3 项"}[i]) {
			t.Fatal(tt.Texts())
		}
		for _, v := range a.current.Peek().sorted {
			copy := v.Files[len(v.Files)-1]
			if !v.Files[0].Matches() || !copy.Matches() || filepath.Base(filepath.Dir(copy.Path)) != v.Captured.Local().Format(time.DateOnly) {
				t.Fatal(v.Files)
			}
		}
		click("完成")
	}
}
