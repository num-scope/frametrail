package desktop

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var (
	Ink     = s.Hex("#182538")
	Muted   = s.Hex("#5D6B80")
	Line    = s.Hex("#DEE4EC")
	Quiet   = s.Hex("#F4F6F9")
	White   = s.Hex("#FFFFFF")
	Error   = s.Hex("#BA4238")
	Title   = s.Of(s.FontWeight(s.Bold), s.FontSize(22), s.TextColor(Ink))
	Strong  = s.Of(s.FontWeight(s.Semibold), s.FontSize(14), s.TextColor(Ink))
	Caption = s.Of(s.FontSize(12), s.TextColor(Muted))
	Small   = s.Of(s.FontSize(11), s.TextColor(Muted))
	Flex    = s.Of(s.Grow(1), s.MinWidth(0), s.MinHeight(0))
	Fixed   = s.NoShrink(true)
)

// Theme 以指定强调色配置当前窗口的浅色主题和文字颜色
func Theme(accent s.Color) {
	t := ui.LightTheme().WithAccent(accent)
	t.Text = Ink
	t.TextMuted = Muted
	t.Radius = 7
	ui.Current().SetTheme(t)
}

// Glyph 将 SVG 路径转换为统一线宽和端点样式的单色图标
func Glyph(path string) *ui.SVG {
	return ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24"><path fill="none" stroke="#000" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" d="` + path + `"/></svg>`))
}

var (
	Add     = Glyph("M5 12h14M12 5v14")
	SaveAs  = Glyph("M4 14v5q0 2 2 2h12q2 0 2-2v-5M12 3v12M7 10l5 5 5-5")
	Folder  = Glyph("M2.5 7v12q0 1 1 1h17q1 0 1-1V8q0-1-1-1h-10L8 4H4q-1.5 0-1.5 1.5V7ZM3 10h18")
	Bin     = Glyph("M4 6h16M9 6V3h6v3M6 6l1 15h10l1-15M10 10v7M14 10v7")
	Edit    = Glyph("M4 15L16 3l5 5L9 20l-6 1zM13 6l5 5")
	Back    = Glyph("M9 6l-6 6 6 6M3 12h11q6 0 6 6")
	Next    = Glyph("M9 5l7 7-7 7")
	Close   = Glyph("M6 6l12 12M6 18L18 6")
	Refresh = Glyph("M4 11a8 8 0 0 1 14-4l2 3m0-6v6h-6M20 14a8 8 0 0 1-14 3l-2-3m0 6v-6h6")
	Play    = Glyph("M6 4l13 8-13 8Z")
	Stop    = Glyph("M5 5h14v14H5z")
	File    = Glyph("M5 3h9l5 5v13H5ZM14 3v6h5M9 13h6M9 17h4")
)

// Action 创建带文字和可选图标的操作按钮，primary 决定是否使用强调色
func Action(text string, ico *ui.SVG, primary bool, fn func()) ui.Element {
	var e ui.Element
	if primary {
		e = ui.PrimaryButton("")
	} else {
		e = ui.Button("")
	}
	return e.Label(text).Style(s.Height(34), s.MinWidth(72), s.Cursor(s.CursorPointer), s.Padding(0, 13), s.Gap(6), s.Radius(8), Fixed).OnClick(fn).Children(func() {
		if ico != nil {
			ui.Icon(ico).Style(s.Width(16), s.Height(16))
		}
		ui.Text(text).Style(s.FontWeight(s.Medium), s.NoWrap(true))
	})
}

// Tool 创建图标按钮，复用 title 作为悬停提示和辅助功能标签
func Tool(title string, ico *ui.SVG, fn func()) ui.Element {
	return ui.Button("").Label(title).Tooltip(title).Style(Fixed, s.Cursor(s.CursorPointer), s.Width(30), s.Height(30), s.Padding(0), s.BorderWidth(0), s.Shadow(s.BoxShadow{}), s.Background(s.Transparent), s.TextColor(Muted), s.Hover(s.Background(s.Hex("#E7ECF3")), s.TextColor(Ink))).OnClick(fn).Children(func() {
		ui.Icon(ico).Style(s.Width(16), s.Height(16))
	})
}

// Dot 绘制直径为 size 的固定大小圆点，用于在不同视图中标识同一来源
func Dot(c s.Color, size float32) {
	ui.Box().Style(s.Width(size), s.Height(size), s.Background(c), s.Radius(size/2), Fixed)
}

// Rule 绘制占满容器宽度的水平分隔线，避免布局收缩时线条消失
func Rule() { ui.Box().Style(s.Height(1), s.Background(Line), s.Width(s.Fill), Fixed) }
