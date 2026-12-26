package main

import (
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	d "github.com/num-scope/frametrail/internal/desktop"
	lib "github.com/num-scope/frametrail/internal/library"
)

// modalView 根据弹窗类型构建表单或预览，编辑中的值保留在弹窗内，确认后才写回相册
func (a *app) modalView(m *modal, panel ui.Element) {
	panel.Style(s.Width(478), s.Padding(24), s.Gap(16))
	t := a.current.Peek()
	b := t.album
	header := func(label string) {
		panel.Label(label)
		ui.Row().Style(s.Gap(10), d.Fixed).Children(func() {
			ui.Text(label).Style(d.Title, s.FontSize(18), s.SingleLine(true), d.Flex)
			total := len(m.frames)
			show := func(i int) { a.showFrame(m.frames, i) }
			if m.kind == "pairs" {
				total = len(t.pairs)
				show = func(i int) { a.showPair(t, i) }
			}
			if total > 1 {
				prev := func() { show(m.position - 1) }
				next := func() { show(m.position + 1) }
				d.Tool("上一项", previous, prev).Disabled(m.position == 0)
				ui.Textf("%d / %d", m.position+1, total).Style(d.Caption, d.Fixed)
				d.Tool("下一项", d.Next, next).Disabled(m.position == total-1)
				ui.Shortcut(0, ui.KeyLeft, prev)
				ui.Shortcut(0, ui.KeyRight, next)
			}
			switch m.kind {
			case "new", "rename", "remove", "jump", "track", "report":
			default:
				d.Tool("关闭", d.Close, a.close)
			}
		})
	}
	warning := ui.NewSignal("")
	errText := func() {
		ui.Show(func() bool { return warning.Get() != "" }, func() { ui.Text(warning).Style(d.Caption, s.TextColor(d.Error)) })
	}
	switch m.kind {
	case "inputs":
		header("管理来源")
		a.inputs(t, warning)
		errText()
	case "import":
		header("导入素材")
		ui.Text("按时间排列照片和视频，重复文件只显示一次。原文件留在原处。").Style(d.Caption)
		ui.Row().Style(s.Gap(10)).Children(func() {
			d.Action("选择文件夹", d.Folder, true, func() { a.pick(true) }).Style(d.Flex)
			d.Action("选择文件", d.File, false, func() { a.pick(false) }).Style(d.Flex)
		})
		if len(b.Inputs) > 0 {
			d.Action("扫描新增文件", d.Refresh, false, func() { a.run("补导", nil, "") })
		}
	case "organize":
		header("按日期整理")
		a.organizePreview(t, m)
	case "alignment":
		header("核对时差")
		a.alignmentPreview(t, warning)
	case "saved":
		header("副本已保存")
		ui.Text(a.report.Peek()).Style(d.Caption).Selectable()
		errText()
		ui.Row().Style(s.Gap(8)).Children(func() {
			ui.Spacer()
			d.Action("完成", nil, false, a.close)
			d.Action("打开文件夹", d.Folder, true, func() {
				if err := mygo.Shell.OpenPath(m.id); err != nil {
					warning.Set(err.Error())
					return
				}
				a.close()
			})
		})
	case "export":
		header("导出相册")
		d.Action("按日期整理", calendar, true, func() { a.open("organize", "") })
		ui.Textf("将相册的 %d 项复制到 %d 个日期文件夹，原件不动。", len(t.sorted), len(t.days)).Style(d.Caption)
		d.Rule()
		d.Action("复制到同一文件夹", d.Folder, false, func() {
			a.close()
			d.Choose(a.win, mygo.OpenDialogOptions{Title: "选择归档目录", Directory: true}, func(paths []string) { a.run("归档", nil, paths[0]) })
		})
		ui.Text("按时间重命名副本，方便按顺序浏览。").Style(d.Caption)
		d.Rule()
		d.Action("导出时间线 CSV", d.SaveAs, false, func() {
			a.close()
			d.Export(a.win, "导出时间线", "FrameTrail.csv", b.CSV(), notify)
		})
		ui.Text("包含本机路径和设备名称，分享前请检查。").Style(d.Caption)
	case "report":
		header("处理报告")
		ui.ScrollView().Style(s.MaxHeight(300)).Children(func() { ui.Text(a.report.Peek()).Style(d.Caption).Selectable() })
		d.Action("完成", nil, true, a.close)
	case "jump":
		header("跳转到页码")
		n, _ := strconv.Atoi(m.id)
		draft := ui.NewSignal(fmt.Sprint(a.page.Peek() + 1))
		save := func() {
			page, e := strconv.Atoi(strings.TrimSpace(draft.Peek()))
			if e != nil || page < 1 || page > n {
				warning.Set("请输入 1 至 " + m.id + " 的页码")
				return
			}
			a.page.Set(page - 1)
			a.close()
		}
		ui.TextInput(draft).OnSubmit(save).Label("页码").Style(s.Height(34)).Focus()
		errText()
		ui.Row().Style(s.Gap(8)).Children(func() { ui.Spacer(); d.Action("取消", nil, false, a.close); d.Action("跳转", nil, true, save) })
	case "new", "rename":
		title, submit := "新建相册", "创建"
		value := ""
		if m.kind == "rename" {
			title, submit = "相册设置", "保存"
			value = b.Name
		}
		header(title)
		draft := ui.NewSignal(value)
		save := func() {
			if err := a.albumChange(draft.Peek(), m.kind == "new"); err != nil {
				warning.Set(err.Error())
			}
		}
		ui.TextInput(draft).OnSubmit(save).Label("相册名称").Placeholder("相册名称").Style(s.Height(34)).Focus()
		errText()
		ui.Row().Style(s.Gap(8)).Children(func() {
			if m.kind == "rename" {
				d.Action("移除相册", d.Bin, false, func() { a.open("remove", "") }).Style(s.TextColor(d.Error))
			}
			ui.Spacer()
			d.Action("取消", nil, false, a.close)
			d.Action(submit, nil, true, save).Disabled(func() bool { return strings.TrimSpace(draft.Get()) == "" })
		})
	case "remove":
		header("移除相册？")
		ui.Text("将移除「" + b.Name + "」的校时记录、文件引用和预览。原件和归档副本会保留。")
		errText()
		ui.Row().Style(s.Gap(10)).Children(func() {
			ui.Spacer()
			d.Action("取消", nil, false, a.close)
			d.Action("确认移除", d.Bin, false, func() {
				if err := a.removeAlbum(); err != nil {
					warning.Set(err.Error())
				}
			}).Style(s.TextColor(d.Error))
		})
	case "track":
		header("来源设置")
		tr := b.Tracks[m.id]
		label := ui.NewSignal(tr.Label)
		delta := ui.NewSignal(fmt.Sprintf("%.3f", tr.Offset.Seconds()))
		pending := ui.NewSignal(false)
		ui.Column().Style(s.Gap(6)).Children(func() {
			ui.Text("来源名称").Style(d.Strong)
			ui.TextInput(label).Label("来源名称").Placeholder("来源名称").Style(s.Height(34))
			ui.Text(tr.Folder).Style(d.Caption, s.SingleLine(true)).Tooltip(tr.Folder)
		})
		d.Rule()
		if t.datedPhotos[m.id] >= 3 {
			offsetSuggestion(t, m.id, delta, pending)
		}
		ui.Column().Style(s.Gap(8)).Children(func() {
			ui.Text("时间偏移（秒）").Style(d.Strong)
			ui.Row().Style(s.Gap(8)).Disabled(pending).Children(func() {
				ui.TextInput(delta).Label("校正秒数").Style(d.Flex, s.Height(34))
				for _, n := range []int{-1, 1} {
					d.Action(fmt.Sprintf("%+d 小时", n), nil, false, func() {
						v, e := strconv.ParseFloat(strings.TrimSpace(delta.Peek()), 64)
						if e != nil || math.IsNaN(v) || math.IsInf(v, 0) {
							warning.Set("请输入有效秒数")
							return
						}
						warning.Set("")
						delta.Set(fmt.Sprintf("%.3f", v+float64(n)*3600))
					})
				}
				d.Action("归零", nil, false, func() { delta.Set("0.000"); warning.Set("") })
			})
			ui.Textf("正值推迟，负值提前。仅校正此来源的 %d 项，原件时间不变。", t.counts[m.id]).Style(d.Caption)
		})
		errText()
		ui.Row().Style(s.Gap(8)).Children(func() {
			ui.Spacer()
			d.Action("取消", nil, false, a.close)
			d.Action("应用校正", adjust, true, func() {
				secs, e := strconv.ParseFloat(strings.TrimSpace(delta.Peek()), 64)
				if e != nil || math.IsNaN(secs) || math.Abs(secs) > 366*86400 {
					warning.Set("请输入有效秒数，范围为正负 366 天")
					return
				}
				if err := a.updateTrack(m.id, strings.TrimSpace(label.Peek()), time.Duration(math.Round(secs*1000))*time.Millisecond); err != nil {
					warning.Set(err.Error())
				}
			}).Disabled(func() bool {
				secs, err := strconv.ParseFloat(strings.TrimSpace(delta.Get()), 64)
				return pending.Get() || strings.TrimSpace(label.Get()) == tr.Label && err == nil && math.Round(secs*1000) == float64(tr.Offset.Milliseconds())
			})
		})
	case "preview", "compare", "pairs":
		var items []lib.Item
		ids := []string{m.id}
		if m.kind == "compare" || m.kind == "pairs" {
			pair := a.selected.Peek()
			if m.other != "" {
				pair = [2]string{m.id, m.other}
			}
			ids = pair[:]
		}
		for _, id := range ids {
			if v, ok := b.Find(id); ok {
				items = append(items, v)
			}
		}
		if len(items) == 0 {
			header("未找到素材")
			return
		}
		if len(items) == 1 {
			panel.Style(s.Width(func() float32 { return min(1040, ui.Current().Size().Get().Width-90) }), s.MaxHeight(s.Percent(95)), s.Gap(11))
			header(items[0].Name())
		} else {
			panel.Style(s.Width(func() float32 { return min(1170, ui.Current().Size().Get().Width-54) }), s.MaxHeight(s.Percent(95)), s.Gap(10))
			if items[0].Source == items[1].Source {
				header("并排对照")
			} else {
				header("双视角")
			}
		}
		a.preview(b, items)
	}
}

// inputs 管理补导路径并提供校验入口，移除路径时保留已导入素材和可撤销的相册快照
func (a *app) inputs(t *timeline, warning *ui.Signal[string]) {
	b := t.album
	if len(b.Inputs) > 0 {
		ui.Text("这里的文件夹可以再次扫描，只添加新内容。移除路径会保留已导入的素材。").Style(d.Caption)
		ui.List(b.Inputs, func(f lib.Input) string { return f.Path }, func(f lib.Input, row ui.ListRow) {
			ui.Row().Style(s.Gap(10), s.Height(54)).Children(func() {
				icon := d.File
				if f.Folder {
					icon = d.Folder
				}
				ui.Icon(icon).Style(s.TextColor(blue), s.Width(18), s.Height(18))
				ui.Column().Style(s.Gap(4), d.Flex).Tooltip(f.Path).Children(func() {
					ui.Text(filepath.Base(f.Path)).Style(d.Strong, s.SingleLine(true))
					ui.Text(filepath.Dir(f.Path)).Style(d.Caption, s.SingleLine(true))
				})
				d.Tool("移除补导路径 "+f.Path, d.Close, func() {
					copy := b
					copy.Inputs = slices.DeleteFunc(slices.Clone(b.Inputs), func(in lib.Input) bool { return in.Path == f.Path })
					if err := a.store.Save(copy); err != nil {
						warning.Set(err.Error())
						return
					}
					updated := *t
					updated.album = copy
					a.lastUndo = &b
					a.current.Set(&updated)
					a.open("inputs", "")
				})
			})
		}).RowHeight(54).Style(s.Height(float32(min(len(b.Inputs), 5) * 54)))
	} else {
		ui.Text("没有可补导的路径").Style(d.Caption)
	}
	ui.Row().Style(s.Gap(8)).Children(func() {
		if a.report.Peek() != "" {
			d.Action("处理报告", d.File, false, func() { a.open("report", "") })
		}
		ui.Spacer()
		if len(b.Items) > 0 {
			d.Action("校验原件与副本", nil, false, func() { a.run("校验", nil, "") }).Tooltip("检查文件是否可读、内容是否匹配")
		}
		if len(b.Inputs) > 0 {
			d.Action("扫描新增文件", d.Refresh, true, func() { a.run("补导", nil, "") })
		}
	})
}

// offsetSuggestion 从拍摄时间已知的照片中选择参照来源，异步估算偏移并将建议值填入编辑框
//
// 关闭弹窗后丢弃迟到的结果，应用校正仍需用户确认
func offsetSuggestion(t *timeline, target string, field *ui.Signal[string], pending *ui.Signal[bool]) {
	b := t.album
	var choices []string
	byName := map[string]string{}
	for _, id := range b.Sources() {
		if id == target || t.datedPhotos[id] < 3 {
			continue
		}
		label := fmt.Sprintf("%d. %s", len(choices)+1, b.Tracks[id].Label)
		choices = append(choices, label)
		byName[label] = id
	}
	if len(choices) == 0 {
		return
	}
	reference := ui.NewSignal(choices[0])
	tip := ui.NewSignal("至少需要 3 对相似照片，拍摄跨度不少于 30 秒")
	closed := false
	ui.OnCleanup(func() { closed = true })
	c := ui.Current()
	ui.Row().Style(s.Gap(9)).Children(func() {
		ui.Text("参照来源").Style(d.Strong)
		ui.Select(reference, choices).Label("参照来源").Style(d.Flex, s.Height(34)).Disabled(pending).OnChange(func() { tip.Set("更换参照来源后，请重新估算。") })
		ui.Button("估算时差").Style(s.Height(34)).Disabled(pending).OnClick(func() {
			pending.Set(true)
			tip.Set("正在匹配画面…")
			id := byName[reference.Peek()]
			go func() {
				guess, ok := b.EstimateOffset(id, target)
				c.Post(func() {
					if closed {
						return
					}
					pending.Set(false)
					if !ok {
						tip.Set("未匹配到足够的照片，可改为手动校时。")
						return
					}
					field.Set(fmt.Sprintf("%.3f", guess.Offset.Seconds()))
					tip.Set(fmt.Sprintf("找到 %d 对相似画面，建议偏移 %+.3f 秒", guess.Matches, guess.Offset.Seconds()))
				})
			}()
		})
	})
	ui.Text(tip).Style(d.Caption, s.MaxLines(2), s.MarginTop(-6))
}
