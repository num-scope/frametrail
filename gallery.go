package main

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	d "github.com/num-scope/frametrail/internal/desktop"
	lib "github.com/num-scope/frametrail/internal/library"
)

const perPage = 12

// filters 只展示当前相册有结果的分类，通过原始编号保持各筛选条件的含义不变
func (a *app) filters(t *timeline) bool {
	mixed := t.videos > 0 && t.videos < len(t.sorted)
	active := a.filter.Peek()
	var keys []int
	subset := func(count int) bool { return count > 0 && count < len(t.sorted) }
	for key, show := range []bool{true, mixed, mixed, subset(len(t.near)), subset(t.fallback), subset(len(t.angles)), len(a.missing.Get()) > 0} {
		if show || key == active {
			keys = append(keys, key)
		}
	}
	hasTabs := len(keys) > 1
	ui.Row().Style(s.Height(58), s.MarginTop(3), d.Fixed, s.Gap(12),
		s.When(hasTabs, s.BorderWidth(0, 0, 1, 0), s.BorderColor(d.Line))).Children(func() {
		if hasTabs {
			labels := []string{"全部", "照片", "视频", "相似", "修改时间", "多视角", "待检查"}
			index := ui.NewSignal(slices.Index(keys, active))
			ui.Watch(a.filter.Get, func(current, _ int) {
				if i := slices.Index(keys, current); i >= 0 {
					index.Set(i)
				}
			})
			tabs := ui.TabsBase(index)
			tabs.List.OnChange(func() { a.page.Set(0); a.filter.Set(keys[index.Peek()]) }).Label("筛选素材").Style(s.Direction(s.Horizontal), s.Gap(19), d.Fixed).Children(func() {
				for _, key := range keys {
					title := labels[key]
					tab := tabs.Tab().Label(title).Style(s.Height(57), s.Padding(0), s.Align(s.Center), s.Justify(s.Center),
						s.FontSize(14), s.FontWeight(s.Medium), s.TextColor(d.Muted), s.Hover(s.TextColor(d.Ink)),
						s.BorderWidth(0, 0, 2, 0), s.BorderColor(s.Transparent), s.Checked(s.TextColor(blue), s.FontWeight(s.Semibold), s.BorderColor(blue)))
					switch key {
					case 5:
						tab.Tooltip("拍摄时间相差不超过 2 秒或时段重叠的其他来源画面")
					case 4:
						tab.Tooltip("没有拍摄时间，改用文件修改时间排序的素材")
					case 3:
						tab.Tooltip("5 秒内拍下的相似照片")
					}
					tab.Children(func() { ui.Text(title) })
				}
			})
			ui.Spacer()
		} else {
			ui.Dynamic(func() {
				first, last := t.album.Time(t.sorted[0]), t.album.Time(t.sorted[len(t.sorted)-1])
				a.dateRow(t, first, last, len(t.sorted))
			})
		}
		search := ui.SearchField(&a.search).Placeholder("搜索文件、来源、日期").OnChange(func() { a.page.Set(0) }).Label("搜索").Style(s.Width(198), s.MinWidth(184), s.Height(32))
		ui.Shortcut(ui.Cmd, ui.KeyF, func() {
			if a.dialog.Peek() == nil {
				search.Focus()
			}
		})
	})
	return hasTabs
}

// dateRow 展示日期范围和对照入口，选图时在同一位置提示下一步
func (a *app) dateRow(t *timeline, first, last time.Time, count int) {
	pair := a.selected.Get()
	if a.picking.Get() {
		label := "点选两项，并排查看"
		if pair[0] != "" {
			label = "再点一项，即可并排查看"
		}
		ui.Text(label).Style(d.Strong, s.TextColor(blue))
		ui.Spacer()
		d.Action("取消对照", nil, false, a.clearPair)
		return
	}
	if pair[0] != "" {
		a.selection(t, pair)
		return
	}
	if count > 0 {
		when := first.Format("2006 年 1 月 2 日")
		if first.Format(time.DateOnly) != last.Format(time.DateOnly) {
			when = first.Format("2006.01.02") + " – " + last.Format("2006.01.02")
		}
		ui.Text(when).Style(d.Strong, s.SingleLine(true), s.MinWidth(0))
		if count < len(t.sorted) {
			ui.Textf("%d 项", count).Style(d.Caption)
		}
	}
	ui.Spacer()
	if len(t.sorted) >= 2 && !(len(t.sorted) == 2 && (t.videos == 2 || len(t.pairs) == 1)) {
		label := "选两项对照"
		if t.videos == 0 {
			label = "对比照片"
		}
		d.Action(label, compare, false, func() {
			if len(t.sorted) == 2 {
				a.compareItems(t.sorted[0].ID, t.sorted[1].ID)
				return
			}
			a.picking.Set(true)
		}).Disabled(func() bool { return a.busy.Get() != "" })
	}
}

// gallery 根据来源、分类和搜索词筛选时间线，只为当前页创建缩略图控件
func (a *app) gallery(t *timeline) {
	hasTabs := a.filters(t)
	// 首次搜索时再拼接文件名、来源和校正时间，后续输入可复用同一份搜索文本
	var searchable []string
	ui.Dynamic(func() {
		query := strings.ToLower(strings.TrimSpace(a.search.Get()))
		id, filter := a.source.Get(), a.filter.Get()
		missing := a.missing.Get()
		if query != "" && searchable == nil {
			searchable = make([]string, len(t.sorted))
			for i, v := range t.sorted {
				searchable[i] = strings.ToLower(v.Name() + " " + t.album.Tracks[v.Source].Label + " " + t.album.Time(v).Format("2006-01-02 15:04:05"))
			}
		}
		files := make([]*lib.Item, 0, len(t.sorted))
		for i := range t.sorted {
			v := &t.sorted[i]
			if id != "" && v.Source != id {
				continue
			}
			if filter == 1 && v.Movie || filter == 2 && !v.Movie || filter == 3 && !t.near[v.ID] || filter == 4 && !v.Fallback {
				continue
			}
			if filter == 5 && t.angles[v.ID] == "" || filter == 6 && !missing[v.ID] {
				continue
			}
			if query != "" && !strings.Contains(searchable[i], query) {
				continue
			}
			files = append(files, v)
		}
		pageCount := max(1, (len(files)+perPage-1)/perPage)
		ui.Dynamic(func() {
			page := min(a.page.Get(), pageCount-1)
			base := page * perPage
			f := files[base:min(len(files), base+perPage)]
			sameDay := false
			var start, end time.Time
			if len(f) > 0 {
				start, end = t.album.Time(*f[0]), t.album.Time(*f[len(f)-1])
				sameDay = start.Format(time.DateOnly) == end.Format(time.DateOnly)
			}
			if hasTabs || pageCount > 1 || len(files) > 0 && len(files) < len(t.sorted) {
				ui.Row().Style(s.Gap(8), d.Fixed, s.Height(49)).Children(func() {
					if hasTabs {
						ui.Dynamic(func() { a.dateRow(t, start, end, len(files)) })
					} else {
						ui.Textf("%d 项", len(files)).Style(d.Caption)
						ui.Spacer()
					}
					if pageCount > 1 {
						d.Tool("上一页", previous, func() { a.page.Set(page - 1) }).Disabled(page == 0)
						ui.Button(fmt.Sprintf("%d / %d", page+1, pageCount)).OnClick(func() { a.open("jump", fmt.Sprint(pageCount)) }).Tooltip("跳转到指定页")
						d.Tool("下一页", d.Next, func() { a.page.Set(page + 1) }).Disabled(page == pageCount-1)
					}
				})
			}
			if len(f) == 0 {
				ui.Column().Style(d.Flex, s.Align(s.Center), s.Justify(s.Center), s.Gap(16), s.Padding(0, 0, 68)).Children(func() {
					msg := "没有符合条件的素材"
					if query == "" && filter == 5 {
						msg = "未找到拍摄时间相近的不同来源素材"
					}
					ui.Text(msg).Style(d.Strong)
					d.Action("清除筛选", nil, false, func() { a.source.Set(""); a.filter.Set(0); a.search.Set(""); a.page.Set(0) })
				})
				return
			}
			size := ui.Current().Size()
			// 少量素材铺满一行，翻到多页相册的末页时仍保留原来的列宽
			columns := min(4, max(2, len(files)))
			height := func() float32 {
				width := (size.Get().Width - sidebarWidth - 62 - float32(14*(columns-1))) / float32(columns)
				return min(300, max(104, width*2/3))
			}
			ui.ScrollView().Style(d.Flex, s.Gap(17), s.Padding(0, 6, 8, 0)).Children(func() {
				for i := 0; i < len(f); i += columns {
					ui.Row().Style(s.Gap(14), d.Fixed).Children(func() {
						for j := i; j < i+columns; j++ {
							if j >= len(f) {
								ui.Box().Style(d.Flex)
								continue
							}
							a.tile(t, files, base+j, sameDay, height)
						}
					})
				}
			})
		})
	})
}

// selection 展示已选素材和清除入口，选满两项后允许打开双视角对照
func (a *app) selection(t *timeline, pair [2]string) {
	for i, id := range pair {
		if id == "" {
			break
		}
		v, ok := t.album.Find(id)
		if !ok {
			continue
		}
		ui.Text(string(rune('A'+i))).Style(s.TextColor(blue), s.FontWeight(s.Bold), d.Fixed)
		ui.Text(v.Name()).Style(s.SingleLine(true), s.MinWidth(0), s.MaxWidth(114)).Tooltip(v.Name())
	}
	ui.Spacer()
	d.Action("清除选择", nil, false, a.clearPair).Tooltip("Esc")
	if pair[1] != "" {
		d.Action("并排查看", compare, true, func() { a.open("compare", "") }).Disabled(func() bool { return a.busy.Get() != "" })
	} else {
		ui.Text("再选一项即可对照").Style(d.Caption, d.Fixed)
	}
}

// tile 异步加载一项素材的预览，保留它在完整筛选结果中的位置以便跨页浏览
func (a *app) tile(t *timeline, files []*lib.Item, index int, sameDay bool, height func() float32) {
	v := *files[index]
	id, label := v.ID, v.Name()
	selected := func() bool { p := a.selected.Get(); return p[0] == id || p[1] == id }
	preview := func() {
		if a.picking.Peek() {
			a.toggle(id)
		} else {
			a.showFrame(files, index)
		}
	}
	source := t.album.Tracks[v.Source].Label
	stamp := t.album.Time(v).Format("15:04:05")
	if !sameDay {
		stamp = t.album.Time(v).Format("01-02  15:04")
	}
	if len(t.counts) == 1 {
		source = label
	}
	detail := label + "\n" + t.album.Time(v).Format("2006-01-02 15:04:05")
	if len(t.counts) > 1 {
		detail += "  ·  " + source
	}
	if t.album.Tracks[v.Source].Offset != 0 {
		detail += "（校正时间）"
	} else if v.Fallback {
		detail += "（文件修改时间）"
	}
	ui.Column().Style(d.Flex, s.Gap(6)).Children(func() {
		over := ui.NewSignal(false)
		ui.Box().OnHover(over.Set).Style(s.Height(height), s.Width(s.Fill), s.Radius(9), s.Overflow(s.Clip), s.Background(d.Quiet)).Children(func() {
			path := a.store.Thumb(t.album.ID, id)
			ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).
				Label("预览 " + label).Tooltip(detail).OnClick(preview).Children(func() {
				bitmap := ui.NewAsync(func() string { return path }, func(ctx context.Context, path string) (*ui.Bitmap, error) {
					data, err := os.ReadFile(path)
					if err != nil {
						return nil, err
					}
					return ui.DecodeBitmap(data)
				})
				ui.Dynamic(func() {
					if img := bitmap.Get(); img != nil {
						ui.Image(img).Fit(ui.Cover).Style(s.Width(s.Fill), s.Height(s.Fill))
					} else {
						ui.Icon(stack).Style(s.Width(24), s.Height(24), s.TextColor(d.Muted))
					}
				})
			})
			ui.Show(selected, func() {
				ui.Box().IgnoreInput(true).Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0),
					s.BorderWidth(3), s.BorderColor(blue), s.Radius(9), s.Background(s.Hex("#2458CC14")))
			})
			ui.Button(func() string {
				p := a.selected.Get()
				if p[0] == id {
					return "A"
				}
				if p[1] == id {
					return "B"
				}
				return ""
			}).Label("选择 "+label).Tooltip(func() string {
				if selected() {
					return "取消选择"
				}
				if a.selected.Get()[1] != "" {
					return "替换对照中的 B"
				}
				return "选入对照"
			}).Style(s.Position(s.Absolute), s.Right(8), s.Top(8), s.Width(24), s.Height(24), s.Padding(0), s.Radius(12),
				s.Background(s.Hex("#16253E4D")), s.BorderWidth(1.5), s.BorderColor(d.White), s.TextColor(d.White), s.FontWeight(s.Bold),
				s.Opacity(0), s.When(func() bool { return over.Get() || a.picking.Get() || a.selected.Get()[0] != "" }, s.Opacity(1)), s.FocusVisible(s.Opacity(1)), s.Hover(s.Background(blue), s.Opacity(1)), s.When(selected, s.Background(blue))).OnClick(func() { a.toggle(id) })
			if v.Movie {
				ui.Row().IgnoreInput(true).Style(s.Position(s.Absolute), s.Bottom(8), s.Right(8), s.Gap(4), s.Radius(5), s.Padding(3, 6), s.Background(s.Hex("#101A2EBB"))).Children(func() {
					ui.Icon(d.Play).Style(s.Width(12), s.Height(12), s.TextColor(d.White))
					ui.Text(duration(v.Duration)).Style(d.Small, s.TextColor(d.White))
				})
			}
		})
		ui.Row().Style(s.Gap(5), s.Height(27), d.Fixed, s.Padding(0, 1)).Children(func() {
			ui.Row().Style(d.Flex, s.Gap(6), s.Height(s.Fill), s.Cursor(s.CursorPointer)).Tooltip(detail).OnClick(preview).Children(func() {
				if len(t.counts) > 1 {
					d.Dot(t.color(v.Source), 7)
				}
				ui.Text(source).Style(d.Caption, d.Flex, s.SingleLine(true))
				if a.missing.Peek()[id] {
					ui.Text("待检查").Style(d.Caption, s.TextColor(d.Error), d.Fixed)
				} else {
					fallback := v.Fallback && t.fallback != len(t.sorted)
					if fallback {
						stamp = "修改 " + stamp
					}
					ui.Text(stamp).Style(d.Caption, s.FontWeight(s.Medium), s.TextColor(d.Ink), d.Fixed,
						s.When(fallback, s.TextColor(s.Hex("#935617"))))
				}
			})
			if other := t.angles[id]; other != "" {
				d.Tool("对照相近视角 "+label, compare, func() {
					a.compareItems(id, other)
				}).Style(s.TextColor(blue), s.Width(24), s.Height(25))
			}
		})
	})
}

// duration 将时长截到整秒并格式化为分秒，达到一小时后显示小时，负值按零处理
func duration(v time.Duration) string {
	n := max(0, int(v/time.Second))
	if n >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", n/3600, n/60%60, n%60)
	}
	return fmt.Sprintf("%02d:%02d", n/60, n%60)
}
