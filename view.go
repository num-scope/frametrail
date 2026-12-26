package main

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	d "github.com/num-scope/frametrail/internal/desktop"
)

const sidebarWidth = 232

var (
	coal     = s.Hex("#152031")
	blue     = s.Hex("#295FC1")
	tint     = s.Hex("#E3EDFF")
	sideBG   = s.Hex("#F5F7FA")
	hover    = s.Hex("#EAF0F6")
	stack    = d.Glyph("M5 6h14q2 0 2 2v11q0 2-2 2H5q-2 0-2-2V8q0-2 2-2ZM6 3h12M3 17l6-6 5 5 3-3 4 4M15 10h.1")
	adjust   = d.Glyph("M3 6h4m4 0h10M3 17h10m4 0h4M7 3v6h4V3ZM13 14v6h4v-6Z")
	compare  = d.Glyph("M2 5h8v14H2zM14 5h8v14h-8z")
	previous = d.Glyph("M15 5l-7 7 7 7")
	colors   = []s.Color{s.Hex("#4F83D9"), s.Hex("#E28A55"), s.Hex("#289B90"), s.Hex("#9472C3"), s.Hex("#C75679"), s.Hex("#C9A13A")}
)

// view 构建相册主窗口，统一处理文件拖放、弹窗和窗口级快捷键
func (a *app) view() {
	d.Theme(blue)
	dragging := ui.NewSignal(false)
	ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(d.White), s.Align(s.Stretch)).
		OnFileDragOver(dragging.Set).OnFileDrop(a.importFiles).Children(func() {
		a.sidebar()
		ui.Column().Style(d.Flex, s.Padding(24, 28, 16)).Children(func() {
			ui.Dynamic(func() {
				t := a.current.Get()
				a.heading(t)
				if len(t.sorted) == 0 {
					a.empty()
				} else {
					a.nextStep(t)
					a.gallery(t)
				}
			})
		})
	})
	ui.Show(func() bool { return dragging.Get() && a.dialog.Get() == nil && a.busy.Get() == "" }, func() {
		ui.Overlay(func() {
			ui.Column().IgnoreInput(true).Style(s.Position(s.Absolute), s.Top(14), s.Bottom(14), s.Left(sidebarWidth+14), s.Right(14),
				s.Align(s.Center), s.Justify(s.Center), s.Gap(14), s.Padding(24), s.Background(s.Hex("#F3F8FFF5")),
				s.BorderWidth(2), s.BorderColor(blue), s.Radius(14)).Children(func() {
				ui.Icon(stack).Style(s.Width(40), s.Height(40), s.TextColor(blue))
				ui.Text("松开以导入「"+a.current.Peek().album.Name+"」").Style(d.Title, s.MaxLines(2))
			})
		})
	})
	ui.DialogFor(&a.dialog, a.modalView)
	ui.Shortcut(ui.Cmd, ui.KeyO, func() {
		if a.dialog.Peek() == nil {
			a.open("import", "")
		}
	})
	ui.Shortcut(ui.Cmd, ui.KeyN, func() {
		if a.dialog.Peek() == nil {
			a.open("new", "")
		}
	})
	ui.Shortcut(ui.Cmd, ui.KeyZ, a.undo)
	ui.Shortcut(0, ui.KeyEscape, func() {
		if a.dialog.Peek() == nil {
			a.clearPair()
		}
	})
}

// heading 显示当前相册的有效统计，任务执行期间将操作按钮换成进度和停止控件
func (a *app) heading(t *timeline) {
	ui.Row().Style(d.Fixed, s.Gap(8), s.MinHeight(36)).Children(func() {
		ui.Column().Style(d.Flex, s.Gap(5)).Children(func() {
			ui.Row().Style(s.Gap(5)).Children(func() {
				ui.Text(t.album.Name).Style(d.Title, s.SingleLine(true), s.MinWidth(0)).Tooltip(t.album.Name)
				d.Tool("相册设置", d.Edit, func() { a.open("rename", "") }).Disabled(func() bool { return a.busy.Get() != "" })
			})
			var parts []string
			if n := len(t.sorted) - t.videos; n > 0 {
				parts = append(parts, fmt.Sprintf("%d 张照片", n))
			}
			if t.videos > 0 {
				parts = append(parts, fmt.Sprintf("%d 段视频", t.videos))
			}
			if t.copies > 0 {
				parts = append(parts, fmt.Sprintf("%d 份副本", t.copies))
			}
			if len(parts) > 0 {
				ui.Text(strings.Join(parts, "  ·  ")).Style(d.Caption, s.SingleLine(true))
			}
		})
		ui.Dynamic(func() {
			if verb := a.busy.Get(); verb != "" {
				ui.Column().Style(s.Width(230), s.Gap(6)).Children(func() {
					ui.Text(func() string {
						if a.stopping.Get() {
							return "正在保存进度…"
						}
						r := a.progress.Get()
						if r.Total == 0 {
							return "正在准备" + verb + "…"
						}
						return fmt.Sprintf("%s中   %d / %d   %s", verb, r.Done, r.Total, r.Current)
					}).Style(d.Caption, s.SingleLine(true))
					ui.ProgressBar(func() float64 {
						r := a.progress.Get()
						if r.Total == 0 {
							return -1
						}
						return float64(r.Done) / float64(r.Total)
					}).Style(s.Width(s.Fill))
				})
				d.Action("停止", d.Stop, false, func() {
					if a.cancel != nil {
						a.stopping.Set(true)
						a.cancel()
					}
				}).Disabled(&a.stopping).Tooltip("停止并保留进度")
				return
			}
			if a.lastUndo != nil {
				d.Tool("撤销来源设置", d.Back, a.undo)
			}
			if len(t.sorted) > 0 || len(t.album.Inputs) > 0 {
				d.Action("管理来源", d.Folder, false, func() { a.open("inputs", "") })
			} else if a.report.Get() != "" {
				d.Tool("处理报告", d.File, func() { a.open("report", "") })
			}
			if len(t.sorted) > 0 {
				d.Action("导出", d.SaveAs, false, func() { a.open("export", "") })
				d.Action("导入", d.Add, false, func() { a.open("import", "") })
			}
		})
	})
}

// sidebar 列出相册和当前相册的来源，切换来源时从筛选结果的第一页开始显示
func (a *app) sidebar() {
	locked := func() bool { return a.busy.Get() != "" }
	ui.Column().Style(s.Width(sidebarWidth), d.Fixed, s.Background(sideBG), s.Padding(27, 16, 16),
		s.BorderWidth(0, 1, 0, 0), s.BorderColor(d.Line), s.Gap(12)).Disabled(locked).Children(func() {
		ui.Row().Style(s.Padding(0, 4, 0, 12), s.Height(30), d.Fixed).Children(func() {
			ui.Text("相册").Style(d.Strong, s.FontSize(15))
			ui.Spacer()
			d.Tool("新建相册", d.Add, func() { a.open("new", "") })
		})
		ui.Dynamic(func() {
			idx, t := a.index.Get(), a.current.Get()
			list := ui.ScrollView().Style(s.Gap(4), s.MinHeight(48))
			if len(t.counts) == 0 {
				list.Style(d.Flex)
			} else {
				list.Style(s.Height(float32(48*min(5, len(idx.Albums))-4)), d.Fixed)
			}
			list.Children(func() {
				for _, row := range idx.Albums {
					chosen := row.ID == idx.Active
					ui.Row().Style(s.Height(44), s.Padding(0, 12), s.Gap(10), s.Cursor(s.CursorPointer), s.Radius(9), d.Fixed, s.TextColor(d.Ink),
						s.Hover(s.Background(hover)), s.When(chosen, s.Background(tint), s.TextColor(blue), s.FontWeight(s.Semibold))).
						Label("打开 " + row.Name).Tooltip(row.Name).OnClick(func() {
						if !chosen {
							a.switchTo(row.ID)
						}
					}).Children(func() {
						ui.Icon(stack).Style(s.Width(18), s.Height(18), d.Fixed)
						ui.Text(row.Name).Style(d.Flex, s.SingleLine(true))
					})
				}
			})
			if len(t.counts) == 0 {
				return
			}
			ui.Box().Style(s.Height(1), s.Background(d.Line), s.Margin(8, 10, 4), d.Fixed)
			ui.Text("来源").Style(d.Strong, s.Padding(2, 12), s.FontSize(15))
			ui.ScrollView().Style(d.Flex, s.Gap(4)).Children(func() {
				keys := t.album.Sources()
				if len(keys) > 1 {
					keys = append([]string{""}, keys...)
				}
				for _, id := range keys {
					track := t.album.Tracks[id]
					label, n := track.Label, t.counts[id]
					if id == "" {
						label = "所有来源"
						n = len(t.sorted)
					}
					selected := func() bool { return len(t.counts) > 1 && a.source.Get() == id }
					h := float32(42)
					if track.Offset != 0 {
						h = 54
					}
					ui.Row().Style(s.Height(h), s.Gap(5), d.Fixed, s.Radius(9), s.Padding(0, 6, 0, 12), s.Hover(s.Background(hover)),
						s.When(selected, s.Background(tint), s.TextColor(blue))).Children(func() {
						row := ui.Row().Style(d.Flex, s.Height(s.Fill), s.Gap(10)).Label("筛选 " + label)
						if len(t.counts) > 1 {
							row.Style(s.Cursor(s.CursorPointer)).OnClick(func() { a.page.Set(0); a.source.Set(id) })
						}
						if id != "" {
							row.Tooltip(track.Folder)
						}
						row.Children(func() {
							if id == "" {
								ui.Icon(stack).Style(s.Width(16), s.Height(16), d.Fixed)
							} else {
								ui.Box().Style(s.Width(16), s.Align(s.Center), d.Fixed).Children(func() { d.Dot(t.color(id), 9) })
							}
							ui.Column().Style(d.Flex, s.Gap(3)).Children(func() {
								ui.Text(label).Style(s.SingleLine(true), s.FontWeight(s.Medium))
								if track.Offset != 0 {
									ui.Text(shiftText(track.Offset)).Style(d.Small, s.SingleLine(true)).Tooltip(shiftText(track.Offset))
								}
							})
							ui.Textf("%d", n).Style(d.Caption, d.Fixed)
						})
						if id != "" {
							if len(t.counts) > 1 || track.Offset != 0 {
								d.Tool("校时 "+label, adjust, func() { a.open("track", id) }).Tooltip("调整此来源的时间和名称")
							} else {
								d.Tool("来源设置", d.Edit, func() { a.open("track", id) }).Tooltip("编辑名称或调整时间")
							}
						} else {
							ui.Box().Style(s.Width(30), d.Fixed)
						}
					})
				}
			})
		})
	})
}

// color 按来源在当前相册中的固定序号循环取色，保持侧栏与缩略图标记一致
func (t *timeline) color(id string) s.Color { return colors[t.palette[id]%len(colors)] }

// empty 为空相册提供拖放提示和文件、文件夹两个导入入口
func (a *app) empty() {
	ui.Column().Style(d.Flex, s.Align(s.Center), s.Justify(s.Center), s.Gap(22), s.Padding(0, 0, 60)).Children(func() {
		ui.Box().Style(s.Width(224), s.Height(118)).Draw(postcards)
		ui.Column().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Text("拖入照片、视频或文件夹").Style(d.Strong, s.FontSize(19))
			ui.Text("自动按时间排序，合并重复项，还可以按日期分文件夹保存").Style(d.Caption, s.FontSize(13))
		})
		ui.Row().Style(s.Gap(10)).Disabled(func() bool { return a.busy.Get() != "" }).Children(func() {
			d.Action("选择文件夹", d.Folder, true, func() { a.pick(true) })
			d.Action("选择文件", d.File, false, func() { a.pick(false) })
		})
	})
}

// postcards 使用窗口的绘图坐标绘制三张错开的相片，让空相册插画随屏幕缩放保持清晰
func postcards(g *ui.Painter, r ui.Rect) {
	for _, card := range []struct {
		x, y, angle            float32
		sky, glow, back, front string
	}{
		{19, 22, -14, "#90C9F2", "#EFF6FE", "#74B2CA", "#367897"},
		{104, 22, 14, "#FFBC87", "#FFF0CC", "#F59868", "#BE6156"},
		{61, 10, 0, "#8FB7FF", "#FFEACE", "#84A5EA", "#3C68BD"},
	} {
		x, y := r.X+card.x, r.Y+card.y
		g.Transform(ui.Rotation(card.angle).Around(x+50, y+43), func() {
			print := ui.Rect{X: x, Y: y, W: 101, H: 86}
			g.Shadow(print, 9, 0, 4, 10, 0, s.RGBA(29, 59, 114, 0.2))
			g.Fill(print, d.White, 9)
			scene := ui.Rect{X: x + 5, Y: y + 5, W: 91, H: 69}
			g.FillGradient(scene, ui.LinearGradient{Angle: 180, From: s.Hex(card.sky), To: s.Hex(card.glow)}, 5)
			g.Fill(ui.Rect{X: x + 64, Y: y + 16, W: 17, H: 17}, s.Hex("#FFF4D8"), 9)
			for i, ys := range [][]float32{{42, 34, 21, 37, 48, 38, 33, 43}, {54, 47, 45, 49, 56, 51, 46, 44}} {
				var ridge ui.Path
				ridge.MoveTo(x+5, y+68)
				for j, height := range ys {
					ridge.LineTo(x+5+13*float32(j), y+height)
				}
				ridge.LineTo(x+96, y+68)
				ridge.Close()
				g.FillPath(&ridge, s.Hex([]string{card.back, card.front}[i]))
			}
			g.Fill(ui.Rect{X: x + 5, Y: y + 61, W: 91, H: 13}, s.Hex(card.front), 5)
			g.Fill(ui.Rect{X: x + 37, Y: y + 61, W: 30, H: 2}, s.Hex("#FFFFFF80"), 1)
			g.Fill(ui.Rect{X: x + 50, Y: y + 66, W: 22, H: 2}, s.Hex("#FFFFFF55"), 1)
		})
	}
}
