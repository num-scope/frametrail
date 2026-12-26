// Package desktop 提供 FrameTrail 的本地文件读写、系统对话框和通用界面控件
package desktop

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// Support 在当前用户的系统配置目录下创建并返回指定应用的 NumScope 数据目录
func Support(name string) (string, error) {
	root, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(root, "NumScope", name)
	return dir, os.MkdirAll(dir, 0700)
}

// Atomic 在目标文件旁写入并同步临时文件，成功关闭后再重命名，避免写入中断留下半份数据
func Atomic(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".numscope-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// Save 将值编码成带缩进和末尾换行的 JSON，再通过 Atomic 保存到指定路径
func Save(path string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return Atomic(path, append(data, '\n'))
}

// Read 读取不超过 maxBytes 字节的文件，多读一个字节以区分刚好达到上限和超限
func Read(path string, maxBytes int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if int64(len(b)) > maxBytes {
		return nil, errors.New("文件超过大小限制")
	}
	return b, err
}

// Choose 异步打开系统选择器，仅在用户选定路径后才在 UI 线程调用 use
func Choose(win *mygo.Window, options mygo.OpenDialogOptions, use func([]string)) {
	c := ui.Current()
	options.Parent = win
	go func() {
		paths, err := mygo.Dialog.Open(options)
		if err != nil {
			mygo.Dialog.Error("打开失败", err.Error())
			return
		}
		if len(paths) > 0 {
			c.Post(func() { use(paths) })
		}
	}()
}

// Export 通过系统保存对话框导出数据，拒绝更改预期扩展名，成功后在 UI 线程调用 done
func Export(win *mygo.Window, title, filename string, data []byte, done func(string)) {
	c := ui.Current()
	go func() {
		path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{Parent: win, Title: title, DefaultPath: filename})
		if err == nil && path == "" {
			return
		}
		if err == nil && !strings.EqualFold(filepath.Ext(path), filepath.Ext(filename)) {
			err = errors.New("请使用 .csv 文件名，避免覆盖媒体原件")
		}
		if err == nil {
			err = Atomic(path, data)
		}
		if err != nil {
			mygo.Dialog.Error("导出失败", err.Error())
			return
		}
		c.Post(func() { done(fmt.Sprintf("已保存到 %s", path)) })
	}()
}
