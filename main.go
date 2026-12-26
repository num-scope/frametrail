// Package main 实现 FrameTrail 桌面应用，负责管理本机相册和多来源媒体时间线
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	d "github.com/num-scope/frametrail/internal/desktop"
	lib "github.com/num-scope/frametrail/internal/library"
)

// dayGroup 记录整理预览中每个日期文件夹将包含的素材数量
type dayGroup struct {
	name  string
	count int
}

// timeline 保存同一份相册快照的排序结果、来源统计和比对候选，供筛选和分页复用
type timeline struct {
	album                        lib.Album
	sorted                       []lib.Item
	near                         map[string]bool
	angles                       map[string]string
	pairs                        [][2]string
	counts, palette, datedPhotos map[string]int
	copies, videos, fallback     int
	days                         []dayGroup
	bytes                        int64
	alignment                    *lib.Estimate
	organized                    string
}

// timelineOf 按校正时间构建时间线，按素材首次出现的顺序为来源分配颜色
func timelineOf(b lib.Album) *timeline {
	t := &timeline{album: b, sorted: b.Ordered(), counts: map[string]int{}}
	t.datedPhotos = make(map[string]int, len(b.Tracks))
	t.palette = make(map[string]int, len(b.Tracks))
	for _, v := range b.Items {
		if _, ok := t.palette[v.Source]; !ok {
			t.palette[v.Source] = len(t.palette)
		}
	}
	t.near = b.Neighbors(t.sorted)
	t.angles = b.Angles(t.sorted)
	// 两项互为最近视角时只保留一组，单向匹配的连拍画面仍可逐一查看
	seen := make(map[string]bool)
	for _, v := range t.sorted {
		if other := t.angles[v.ID]; other != "" {
			if !seen[other] || t.angles[other] != v.ID {
				t.pairs = append(t.pairs, [2]string{v.ID, other})
			}
			seen[v.ID] = true
		}
		date := b.DateFolder(v)
		if len(t.days) == 0 || t.days[len(t.days)-1].name != date {
			t.days = append(t.days, dayGroup{name: date})
		}
		t.days[len(t.days)-1].count++
		t.bytes += v.Files[0].Bytes
		if v.Fallback {
			t.fallback++
		}
		t.counts[v.Source]++
		t.copies += len(v.Files) - 1
		if v.Movie {
			t.videos++
		} else if !v.Fallback {
			t.datedPhotos[v.Source]++
		}
	}
	// 自动建议只比对一组来源，避免在导入很多设备时两两遍历相册
	var reference string
	for _, id := range b.Sources() {
		if t.datedPhotos[id] < 3 {
			continue
		}
		if reference == "" {
			reference = id
			continue
		}
		if b.Tracks[id].Offset != 0 {
			continue
		}
		if guess, ok := b.EstimateOffset(reference, id); ok && guess.Offset.Abs() > 1500*time.Millisecond {
			t.alignment = &guess
		}
		break
	}
	return t
}

// modal 描述当前弹窗，单项预览额外保存打开时的筛选结果和位置
type modal struct {
	kind, id, other string
	frames          []*lib.Item
	position        int
}

// showFrame 在当前筛选结果中定位素材，跨页时同步更新预览背后的相册页码
func (a *app) showFrame(files []*lib.Item, i int) {
	if i < 0 || i >= len(files) || a.busy.Peek() != "" {
		return
	}
	ui.Current().CloseToast("feedback")
	a.page.Set(i / perPage)
	a.dialog.Set(&modal{kind: "preview", id: files[i].ID, frames: files, position: i})
}

// app 持有窗口、相册索引和界面状态，后台任务通过 UI 线程更新这些状态
type app struct {
	win                  *mygo.Window
	store                lib.Store
	index                ui.Signal[lib.Index]
	current              ui.Signal[*timeline]
	source, search, busy ui.Signal[string]
	filter, page         ui.Signal[int]
	selected             ui.Signal[[2]string]
	picking              ui.Signal[bool]
	missing              ui.Signal[map[string]bool]
	dialog               ui.Signal[*modal]
	progress             ui.Signal[lib.Report]
	cancel               context.CancelFunc
	report               ui.Signal[string]
	stopping             ui.Signal[bool]
	lastUndo             *lib.Album
}

// startup 恢复上次打开的相册，仅在相册列表为空时创建默认相册
func startup(s lib.Store) (*app, error) {
	idx, err := s.Open()
	if err != nil {
		return nil, err
	}
	a := &app{store: s}
	if len(idx.Albums) == 0 {
		initial := lib.New("我的时间线")
		idx.Albums = []lib.Summary{{ID: initial.ID, Name: initial.Name}}
		idx.Active = initial.ID
		if err := s.Save(initial); err != nil {
			return nil, err
		}
		if err := s.Write(idx); err != nil {
			return nil, err
		}
	}
	a.index.Set(idx)
	album, err := s.Load(idx.Active)
	if err != nil {
		return nil, err
	}
	a.current.Set(timelineOf(album))
	return a, nil
}

// main 启动单实例应用，重复启动时唤起已有窗口
func main() {
	mygo.App.SetName("FrameTrail")
	if !mygo.App.RequestSingleInstanceLock() {
		return
	}
	mygo.App.WhenReady(func() {
		path, err := d.Support("FrameTrail")
		if err != nil {
			log.Fatal(err)
		}
		a, err := startup(lib.Store{Root: path})
		if err != nil {
			go func() { mygo.Dialog.Error("读取相册失败，未改动原文件", err.Error()); mygo.App.Quit() }()
			return
		}
		a.win = mygo.NewWindow(mygo.WindowOptions{Title: "FrameTrail", Width: 1200, Height: 790, MinWidth: 975, MinHeight: 655, StateKey: "main", Content: ui.View(a.view)})
		a.win.OnClose(func(e *mygo.CloseEvent) {
			if a.cancel != nil {
				// 先让后台任务完成取消和保存，避免窗口关闭时中断写入
				e.PreventDefault()
				a.cancel()
				a.stopping.Set(true)
			}
		})
		mygo.App.OnSecondInstance(func(_ []string, _ string) { a.win.Show(); a.win.Focus() })
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

// notify 在 UI 线程显示短时提示，连续操作时用最新结果替换上一条提示
func notify(message string) {
	ui.Current().AddToast(ui.Toast{ID: "feedback", Title: message})
}

// close 关闭当前弹窗并触发弹窗内注册的清理操作
func (a *app) close() { a.dialog.Set(nil) }

// open 在没有后台任务运行时打开弹窗，id 的含义由弹窗类型决定
func (a *app) open(kind, id string) {
	if a.busy.Peek() == "" {
		ui.Current().CloseToast("feedback")
		a.dialog.Set(&modal{kind: kind, id: id})
	}
}

// reset 将时间线恢复到第一页，清空来源、分类、搜索条件和对照选择
func (a *app) reset() {
	a.page.Set(0)
	a.source.Set("")
	a.filter.Set(0)
	a.search.Set("")
	a.clearPair()
}

// clearPair 一并退出选图模式，避免切换相册后点击缩略图仍在选图
func (a *app) clearPair() {
	a.selected.Set([2]string{})
	a.picking.Set(false)
}

// activate 先持久化当前相册的编号，成功后再切换界面并清理上个相册的临时状态
func (a *app) activate(idx lib.Index, b lib.Album) error {
	idx.Active = b.ID
	if err := a.store.Write(idx); err != nil {
		return err
	}
	a.index.Set(idx)
	ui.Current().CloseToast("feedback")
	a.current.Set(timelineOf(b))
	a.lastUndo = nil
	a.report.Set("")
	a.missing.Set(nil)
	a.reset()
	a.close()
	return nil
}

// switchTo 从磁盘加载指定相册，加载或切换失败时提示用户并保留当前视图
func (a *app) switchTo(id string) {
	b, err := a.store.Load(id)
	if err == nil {
		err = a.activate(a.index.Peek(), b)
	}
	if err != nil {
		notify("无法打开相册：" + err.Error())
	}
}

// albumChange 创建并切换到新相册，或在原相册中改名并保留筛选和选择
func (a *app) albumChange(name string, create bool) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("请输入相册名称")
	}
	if len([]rune(name)) > 80 {
		return errors.New("相册名称不能超过 80 个字")
	}
	idx := a.index.Peek()
	idx.Albums = slices.Clone(idx.Albums)
	b := a.current.Peek().album
	if create {
		b = lib.New(name)
		idx.Albums = append(idx.Albums, lib.Summary{ID: b.ID, Name: name})
	} else {
		b.Name = name
		for i := range idx.Albums {
			if idx.Albums[i].ID == b.ID {
				idx.Albums[i].Name = name
			}
		}
	}
	if err := a.store.Save(b); err != nil {
		return err
	}
	if create {
		return a.activate(idx, b)
	}
	if err := a.store.Write(idx); err != nil {
		return err
	}
	a.index.Set(idx)
	renamed := *a.current.Peek()
	renamed.album = b
	if a.lastUndo != nil {
		// 撤销来源设置时会恢复整份快照，需同步新名称以免回退改名
		a.lastUndo.Name = name
	}
	a.current.Set(&renamed)
	a.close()
	return nil
}

// removeAlbum 从相册列表移除当前项，切换成功后再清理其索引和预览缓存
func (a *app) removeAlbum() error {
	idx := a.index.Peek()
	id := idx.Active
	idx.Albums = slices.DeleteFunc(slices.Clone(idx.Albums), func(v lib.Summary) bool { return v.ID == id })
	var b lib.Album
	if len(idx.Albums) == 0 {
		b = lib.New("我的时间线")
		if err := a.store.Save(b); err != nil {
			return err
		}
		idx.Albums = []lib.Summary{{ID: b.ID, Name: b.Name}}
	} else {
		var err error
		b, err = a.store.Load(idx.Albums[0].ID)
		if err != nil {
			return err
		}
	}
	if err := a.activate(idx, b); err != nil {
		return err
	}
	// 只回收应用生成的文件，保留原件和已归档的副本
	for _, path := range []string{filepath.Join(a.store.Root, id+".json"), filepath.Join(a.store.Root, "previews", id)} {
		if _, err := os.Lstat(path); err == nil {
			if err := mygo.Shell.TrashItem(path); err != nil {
				notify("相册已移除，部分缓存无法移到废纸篓：" + err.Error())
			}
		}
	}
	return nil
}

// toggle 切换双视角选择，取消 A 时将 B 前移，两项选满后再选只替换 B
func (a *app) toggle(id string) {
	pair := a.selected.Peek()
	switch id {
	case pair[0]:
		pair = [2]string{pair[1], ""}
	case pair[1]:
		pair[1] = ""
	default:
		if pair[0] == "" {
			pair[0] = id
		} else {
			pair[1] = id
		}
	}
	a.selected.Set(pair)
	if pair[1] != "" && a.picking.Peek() {
		a.picking.Set(false)
		a.open("compare", "")
	}
}

// updateTrack 保存指定来源的名称和绝对时间偏移，成功后保留修改前的相册供撤销
func (a *app) updateTrack(id, name string, offset time.Duration) error {
	if name == "" || len([]rune(name)) > 80 {
		return errors.New("来源名称需要 1 至 80 字")
	}
	if offset > 366*24*time.Hour || offset < -366*24*time.Hour {
		return errors.New("偏移量不能超过 366 天")
	}
	before := a.current.Peek().album
	if prev := before.Tracks[id]; prev.Label == name && prev.Offset == offset {
		a.close()
		return nil
	}
	b := before.Clone()
	t := b.Tracks[id]
	t.Label = name
	t.Offset = offset
	b.Tracks[id] = t
	if err := a.store.Save(b); err != nil {
		return err
	}
	a.lastUndo = &before
	a.current.Set(timelineOf(b))
	a.close()
	a.page.Set(0)
	notify("已更新「" + name + "」")
	return nil
}

// undo 恢复最近一次来源变更前的快照，保存失败时保留再次撤销的机会
func (a *app) undo() {
	if a.lastUndo == nil || a.busy.Peek() != "" || a.dialog.Peek() != nil {
		return
	}
	if err := a.store.Save(*a.lastUndo); err != nil {
		notify(err.Error())
		return
	}
	before := *a.lastUndo
	a.lastUndo = nil
	a.current.Set(timelineOf(before))
	a.page.Set(0)
	notify("已撤销上一次来源设置")
}

// pick 关闭导入弹窗，按 folder 选择文件夹或文件并交给同一导入入口
func (a *app) pick(folder bool) {
	a.close()
	d.Choose(a.win, mygo.OpenDialogOptions{Title: "选取素材", Directory: folder, Multiple: true}, a.importFiles)
}

// importFiles 接收文件选择器或拖放传入的路径，在弹窗或任务占用界面时忽略新请求
func (a *app) importFiles(paths []string) {
	if len(paths) == 0 || a.busy.Peek() != "" || a.dialog.Peek() != nil {
		return
	}
	a.run("导入", paths, "")
}

// run 在后台执行一次导入、补导、校验或归档任务，完成后在 UI 线程更新相册和报告
//
// 同一时刻只允许一个任务持有当前相册的写入权
func (a *app) run(verb string, paths []string, destination string) {
	if a.cancel != nil {
		return
	}
	a.close()
	c := ui.Current()
	ctx, cancel := context.WithCancel(context.Background())
	a.cancel = cancel
	b := a.current.Peek().album
	a.progress.Set(lib.Report{})
	a.report.Set("")
	a.busy.Set(verb)
	a.stopping.Set(false)
	c.CloseToast("feedback")
	progress := func(r lib.Report) { c.Post(func() { a.progress.Set(r) }) }
	go func() {
		var summary string
		var updated *timeline
		var report lib.Report
		var err error
		var dir string
		var missing map[string]bool
		switch verb {
		case "校验":
			report, missing, err = b.Audit(ctx, progress)
			summary = fmt.Sprintf("校验通过 %d 项，%d 项离线、变更或校验不符", report.Skipped, report.Failed)
		case "导入", "补导":
			var job lib.Job
			if verb == "补导" {
				job, err = a.store.Rescan(ctx, b, progress)
			} else {
				job, err = a.store.Import(ctx, b, paths, progress)
			}
			report = job.Report
			// 保存失败时，内存中的导入结果可能超前于磁盘，需重新读取最近一次保存的相册
			if job.SaveErr == nil {
				updated = timelineOf(job.Album)
			} else if saved, e := a.store.Load(b.ID); e == nil {
				updated = timelineOf(saved)
			}
			var parts []string
			for i, count := range []int{report.Added, report.Same, report.Skipped, report.Failed} {
				if count > 0 {
					parts = append(parts, fmt.Sprintf([]string{"已导入 %d 项", "合并 %d 份副本", "跳过 %d 项", "失败 %d 项"}[i], count))
				}
			}
			summary = strings.Join(parts, "，")
			if summary == "" {
				summary = "未找到可导入的照片或视频"
			}
		case "归档", "整理":
			if verb == "整理" {
				report, dir, err = b.ArchiveByDate(ctx, destination, progress)
			} else {
				report, dir, err = b.Archive(ctx, destination, progress)
			}
			var parts []string
			for i, count := range []int{report.Added, report.Skipped, report.Failed} {
				if count > 0 {
					parts = append(parts, fmt.Sprintf([]string{"新复制 %d 项", "已存在 %d 项", "失败 %d 项"}[i], count))
				}
			}
			summary = strings.Join(parts, "，")
			// 即使归档中途停止，已通过回读校验的副本仍可关联到相册
			if len(report.Verified) > 0 {
				relinked := b.WithCopies(report.Verified)
				if e := a.store.Save(relinked); e != nil {
					err = fmt.Errorf("已校验归档，但无法关联副本：%w", e)
				} else {
					updated = timelineOf(relinked)
					if err == nil && report.Failed == 0 {
						summary += "，全部通过校验"
						if verb == "整理" {
							updated.organized = dir
						}
					}
				}
			}
		}
		c.Post(func() {
			cancel()
			a.cancel = nil
			a.busy.Set("")
			if updated != nil {
				a.lastUndo = nil
				a.current.Set(updated)
				saving := verb == "归档" || verb == "整理"
				if saving && report.Failed == 0 && err == nil || !saving && (report.Added > 0 || report.Same > 0) {
					a.missing.Set(nil)
				}
				if report.Added > 0 && verb == "导入" {
					a.reset()
				} else if a.filter.Peek() == 6 && len(a.missing.Peek()) == 0 {
					a.filter.Set(0)
					a.page.Set(0)
				}
			} else if missing != nil && err == nil {
				a.missing.Set(missing)
				if len(missing) == 0 && a.filter.Peek() == 6 {
					a.filter.Set(0)
					a.page.Set(0)
				}
				if len(missing) > 0 {
					a.reset()
					a.filter.Set(6)
				}
			}
			if errors.Is(err, context.Canceled) {
				summary = strings.TrimSuffix("已停止，"+summary, "，")
			} else if err != nil {
				summary = err.Error()
			}
			details := summary
			if dir != "" {
				details += "\n" + dir
			}
			if report.Failed > 0 {
				details += "\n\n异常文件（最多列出 100 项）\n" + strings.Join(report.Problems, "\n")
			}
			a.report.Set(details)
			if dir != "" && err == nil && report.Failed == 0 {
				a.open("saved", dir)
			} else if report.Failed > 0 || err != nil || verb == "校验" {
				a.open("report", "")
			} else {
				notify(summary)
			}
		})
	}()
}
