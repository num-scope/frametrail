package main

import (
	"fmt"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	d "github.com/num-scope/frametrail/internal/desktop"
)

var calendar = d.Glyph("M5 5h14q2 0 2 2v12q0 2-2 2H5q-2 0-2-2V7q0-2 2-2ZM7 3v4M17 3v4M3 10h18M8 15l3 3 5-5")

// dateBasis 说明排序使用的时间，避免把文件修改时间误认为拍摄时间
func (t *timeline) dateBasis() string {
	for _, track := range t.album.Tracks {
		if track.Offset != 0 {
			if t.fallback > 0 {
				return fmt.Sprintf("已按校正后的时间排序，其中 %d 项以文件修改时间为准", t.fallback)
			}
			return "已按校正后的时间排序"
		}
	}
	switch t.fallback {
	case 0:
		return "已按拍摄时间排序"
	case len(t.sorted):
		return "未读到拍摄时间，已按文件修改时间排序"
	default:
		return fmt.Sprintf("已按时间排序，其中 %d 项使用文件修改时间", t.fallback)
	}
}

// shiftText 将来源的校正方向和时长写成适合用户核对的文字
func shiftText(offset time.Duration) string {
	prefix := "推迟"
	if offset < 0 {
		prefix = "提前"
	}
	n := offset.Abs()
	if hours := n / time.Hour; hours > 0 {
		prefix += fmt.Sprintf(" %d 小时", hours)
		n %= time.Hour
	}
	if mins := n / time.Minute; mins > 0 {
		prefix += fmt.Sprintf(" %d 分钟", mins)
		n %= time.Minute
	}
	if n != 0 {
		prefix += fmt.Sprintf(" %g 秒", n.Seconds())
	}
	return prefix
}

// nextStep 只突出当前相册实际可做的一件事，其他导出方式仍可在工具栏使用
func (a *app) nextStep(t *timeline) {
	ui.Dynamic(func() {
		title := fmt.Sprintf("可按日期整理成 %d 个文件夹", len(t.days))
		if len(t.days) == 1 {
			title = "可将这一天的素材保存到新文件夹"
		}
		detail := t.dateBasis() + "。原文件留在原处"
		icon, action := calendar, "预览整理结果"
		run := func() { a.open("organize", "") }
		switch {
		case len(a.missing.Get()) > 0:
			title = fmt.Sprintf("%d 项素材找不到可用的原件或副本", len(a.missing.Get()))
			detail = "接回原设备后重新检查，或拖入存放原件的新文件夹"
			icon, action = d.Refresh, "重新检查"
			run = func() { a.run("校验", nil, "") }
		case t.organized != "":
			title = fmt.Sprintf("已整理到 %d 个日期文件夹", len(t.days))
			detail = fmt.Sprintf("%d 项副本均已校验。原文件留在原处", len(t.sorted))
			icon, action = d.Folder, "打开文件夹"
			run = func() {
				if err := mygo.Shell.OpenPath(t.organized); err != nil {
					notify("无法打开文件夹：" + err.Error())
				}
			}
		case t.alignment != nil:
			guess := t.alignment
			title = fmt.Sprintf("发现 %d 对相似照片，拍摄时间可能有偏差", guess.Matches)
			detail = fmt.Sprintf("以「%s」为准，建议将「%s」%s", t.album.Tracks[guess.Reference].Label, t.album.Tracks[guess.Target].Label, shiftText(guess.Offset))
			icon, action = adjust, "核对时差"
			run = func() { a.open("alignment", guess.Target) }
		case t.videos == 2 && len(t.sorted) == 2:
			title = "两段视频可以并排播放"
			detail = "如果录的是同一场景，打开后点「按声音对齐」同步播放"
			icon, action = compare, "对照视频"
			run = func() { a.compareItems(t.sorted[0].ID, t.sorted[1].ID) }
		case len(t.pairs) > 0:
			title = fmt.Sprintf("找到 %d 组时间相近的画面", len(t.pairs))
			detail = "并排查看不同设备拍到的画面，用左右方向键切换"
			icon, action = compare, "逐组对照"
			if len(t.pairs) == 1 {
				detail, action = "并排查看不同设备拍到的画面", "查看对照"
			}
			run = func() { a.showPair(t, 0) }
		}
		ui.Row().Style(d.Fixed, s.MarginTop(17), s.Padding(14, 16), s.Gap(12), s.Radius(11),
			s.Background(s.Hex("#F1F6FF"))).Children(func() {
			ui.Icon(icon).Style(s.Width(23), s.Height(23), d.Fixed, s.TextColor(blue))
			ui.Column().Style(d.Flex, s.Gap(5)).Children(func() {
				ui.Text(title).Style(d.Strong, s.FontSize(15), s.SingleLine(true)).Tooltip(title)
				ui.Text(detail).Style(d.Caption, s.FontSize(13), s.SingleLine(true)).Tooltip(detail)
			})
			d.Action(action, nil, true, run).Disabled(func() bool { return a.busy.Get() != "" })
		})
	})
}

// showPair 按时间浏览自动配好的不同视角，不改变手动选择
func (a *app) showPair(t *timeline, i int) {
	if i < 0 || i >= len(t.pairs) || a.busy.Peek() != "" {
		return
	}
	pair := t.pairs[i]
	ui.Current().CloseToast("feedback")
	a.dialog.Set(&modal{kind: "pairs", id: pair[0], other: pair[1], position: i})
}

// compareItems 从自动找到的候选进入对照，保留用户手动选择的两项
func (a *app) compareItems(first, second string) {
	if a.busy.Peek() == "" {
		ui.Current().CloseToast("feedback")
		a.dialog.Set(&modal{kind: "compare", id: first, other: second})
	}
}

// fileSize 将文件或整份相册的字节数换算为十进制单位
func fileSize(n int64) string {
	switch {
	case n >= 1e9:
		return fmt.Sprintf("%.2f GB", float64(n)/1e9)
	case n >= 1e6:
		return fmt.Sprintf("%.1f MB", float64(n)/1e6)
	case n >= 1000:
		return fmt.Sprintf("%.1f KB", float64(n)/1e3)
	default:
		return fmt.Sprintf("%d B", n)
	}
}

// organizePreview 逐日显示整份相册去重后的数量，在用户选定保存位置前不创建文件
func (a *app) organizePreview(t *timeline, m *modal) {
	ui.Textf("整个相册共 %d 项，分到 %d 个日期文件夹，约 %s", len(t.sorted), len(t.days), fileSize(t.bytes)).Style(d.Strong)
	ui.Column().Style(s.Radius(10), s.Background(d.Quiet), s.Padding(6, 14)).Children(func() {
		ui.List(t.days, func(day dayGroup) string { return day.name }, func(day dayGroup, _ ui.ListRow) {
			ui.Row().Style(s.Height(39), s.Gap(10), s.Padding(0, 6, 0, 0)).Children(func() {
				ui.Icon(d.Folder).Style(s.Width(18), s.Height(18), s.TextColor(blue))
				ui.Text(day.name).Style(s.FontWeight(s.Medium))
				ui.Spacer()
				ui.Textf("%d 项", day.count).Style(d.Caption)
			})
		}).RowHeight(39).Style(s.Height(float32(min(6, len(t.days)) * 39)))
	})
	ui.Column().Style(s.Gap(5)).Children(func() {
		ui.Text(t.dateBasis()).Style(d.Caption)
		ui.Text("文件名前会加上时间。相同内容只复制一次，不移动或覆盖原件。").Style(d.Caption)
	})
	ui.Row().Style(s.Gap(8)).Children(func() {
		ui.Spacer()
		d.Action("取消", nil, false, a.close)
		d.Action("选择位置并复制", d.Folder, true, func() {
			d.Choose(a.win, mygo.OpenDialogOptions{Title: "选择存放日期文件夹的位置", Directory: true}, func(paths []string) {
				if a.dialog.Peek() == m && a.current.Peek() == t {
					a.run("整理", nil, paths[0])
				}
			})
		})
	})
}

// alignmentPreview 用第一张受影响的照片展示校正前后时间，确认后才应用到整个来源
func (a *app) alignmentPreview(t *timeline, warning *ui.Signal[string]) {
	g := t.alignment
	reference := t.album.Tracks[g.Reference]
	target := t.album.Tracks[g.Target]
	ui.Textf("以「%s」为准，建议将「%s」%s", reference.Label, target.Label, shiftText(g.Offset)).Style(d.Strong)
	for _, v := range t.sorted {
		if v.Source != g.Target || v.Fallback || v.Movie {
			continue
		}
		ui.Column().Style(s.Radius(9), s.Background(d.Quiet), s.Padding(14), s.Gap(7)).Children(func() {
			ui.Text(v.Name()).Style(d.Strong, s.SingleLine(true)).Tooltip(v.Name())
			const layout = "2006-01-02 15:04:05.999"
			ui.Text("校正前    " + t.album.Time(v).Format(layout)).Style(d.Caption)
			ui.Text("校正后    " + v.Captured.Add(g.Offset).Local().Format(layout)).Style(s.TextColor(blue))
		})
		break
	}
	ui.Textf("只调整相册中该来源的 %d 项，可撤销。原文件时间不变。", t.counts[g.Target]).Style(d.Caption)
	ui.Show(func() bool { return warning.Get() != "" }, func() { ui.Text(warning).Style(d.Caption, s.TextColor(d.Error)) })
	ui.Row().Style(s.Gap(8)).Children(func() {
		ui.Spacer()
		d.Action("取消", nil, false, a.close)
		d.Action("应用校正", nil, true, func() {
			if err := a.updateTrack(g.Target, target.Label, g.Offset); err != nil {
				warning.Set(err.Error())
			}
		})
	})
}
