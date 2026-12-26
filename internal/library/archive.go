package library

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// safeField 检查文本去除首尾空白后的首字符，给可能被表格软件当作公式的字段加上单引号
func safeField(value string) string {
	v := strings.TrimSpace(value)
	if len(v) > 0 && strings.ContainsAny(v[:1], "=+-@") {
		return "'" + value
	}
	return value
}

// CSV 按校正时间导出整份相册的 UTF-8 表格，每项保留原始时间、首个路径和内容摘要
func (a Album) CSV() []byte {
	var b bytes.Buffer
	b.WriteString("\ufeff")
	w := csv.NewWriter(&b)
	w.Write([]string{"校正时间", "原始时间", "时间依据", "来源", "偏移秒", "文件名", "文件字节数", "宽", "高", "视频秒数", "本地路径", "相同文件数", "SHA256"})
	for _, v := range a.Ordered() {
		track := a.Tracks[v.Source]
		reason := "拍摄时间"
		if v.Fallback {
			reason = "修改时间（待核对）"
		}
		const layout = "2006-01-02 15:04:05.000 -07:00"
		w.Write([]string{a.Time(v).Format(layout), v.Captured.Format(layout), reason, safeField(track.Label), fmt.Sprintf("%.3f", track.Offset.Seconds()), safeField(v.Name()), strconv.FormatInt(v.Files[0].Bytes, 10), strconv.Itoa(v.Width), strconv.Itoa(v.Height), fmt.Sprintf("%.3f", v.Duration.Seconds()), safeField(v.Files[0].Path), strconv.Itoa(len(v.Files)), v.ID})
	}
	w.Flush()
	return b.Bytes()
}

// Archive 将素材复制到相册专属目录，遇到同名文件时只复用内容一致的文件
//
// 返回报告、目标目录和任务错误，单项失败记入报告，只有通过校验的路径才进入 Verified
func (a Album) Archive(ctx context.Context, parent string, progress func(Report)) (Report, string, error) {
	return a.archive(ctx, parent, false, progress)
}

// ArchiveByDate 在相册目录下按本地日期分组，保留常规文件名并为同一秒的重名素材消歧
func (a Album) ArchiveByDate(ctx context.Context, parent string, progress func(Report)) (Report, string, error) {
	return a.archive(ctx, parent, true, progress)
}

// DateFolder 让整理预览和实际输出使用同一天的本地日期，包含来源的校时结果
func (a Album) DateFolder(v Item) string { return a.Time(v).Format(time.DateOnly) }

// archive 对平铺归档和按日整理使用相同的防覆盖、校验和断点复用策略
func (a Album) archive(ctx context.Context, parent string, byDate bool, progress func(Report)) (Report, string, error) {
	dir := filepath.Join(parent, "FrameTrail-"+a.ID[:12])
	r := Report{Total: len(a.Items), Verified: make(map[string]Location)}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return r, dir, err
	}
	if st, err := os.Lstat(dir); err != nil || !st.IsDir() {
		return r, dir, errors.New("目标路径不是本地目录")
	}
	buf := make([]byte, 1<<20)
	var last time.Time
	// 调用前已核对目标文件内容，此处重新读取属性作为以后判断副本是否变化的基准
	record := func(v Item, target string) error {
		info, err := os.Lstat(target)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() || info.Size() != v.Files[0].Bytes {
			return errors.New("归档内容发生变化，未关联")
		}
		r.Verified[v.ID] = Location{Path: target, Bytes: info.Size(), Modified: info.ModTime().UnixNano()}
		return nil
	}
	var day string
	seen := make(map[string]bool)
	// 同一天的素材在排序后相邻，只保留当天用过的名称
	copyOne := func(v Item) error {
		folder := dir
		at := a.Time(v)
		ext := strings.ToLower(filepath.Ext(v.Name()))
		name := at.Format("20060102-150405.000") + "_" + v.ID[:16] + ext
		if byDate {
			folder = filepath.Join(dir, a.DateFolder(v))
			if folder != day {
				if err := os.Mkdir(folder, 0700); err != nil && !os.IsExist(err) {
					return err
				}
				clear(seen)
				day = folder
			}
			if st, err := os.Lstat(folder); err != nil || !st.IsDir() {
				return errors.New("日期文件夹不可用，请检查同名文件或链接")
			}
			name = at.Format("15-04-05_") + v.Name()
			key := strings.ToLower(name)
			// 对超长、跨平台不合法或同秒重名的文件使用独立的命名格式
			if len(name) > 220 || strings.ContainsAny(name, "\\:*?\"<>|\r\n\t") || seen[key] {
				name = at.Format("15-04-05-") + v.ID[:16] + ext
			}
			seen[key] = true
		}
		target := filepath.Join(folder, name)
		if info, err := os.Lstat(target); err == nil {
			if info.Mode().IsRegular() && info.Size() == v.Files[0].Bytes {
				id, err := digest(ctx, target, nil, buf)
				if err != nil {
					return err
				}
				if id == v.ID {
					if err := record(v, target); err != nil {
						return err
					}
					r.Skipped++
					return nil
				}
			}
			return errors.New("目标文件已存在且内容不一致，未覆盖")
		} else if !os.IsNotExist(err) {
			return err
		}
		path := v.Path()
		if path == "" {
			return errors.New("原件离线或发生变化")
		}
		f, err := os.CreateTemp(folder, ".import-*")
		if err != nil {
			return err
		}
		defer os.Remove(f.Name())
		id, err := digest(ctx, path, f, buf)
		if err == nil {
			err = f.Sync()
		}
		if e := f.Close(); err == nil {
			err = e
		}
		if err != nil {
			return err
		}
		if id != v.ID {
			return errors.New("原件校验失败，请重新导入")
		}
		// 没有拍摄时间的副本再次导入时仍应按原文件的修改时间排序
		if byDate && v.Fallback {
			if err = os.Chtimes(f.Name(), v.Captured, v.Captured); err != nil {
				return err
			}
		}
		if err = os.Link(f.Name(), target); err != nil {
			// exFAT 等文件系统可能不支持硬链接，改用排他创建，防止覆盖并发写入的文件
			if os.IsExist(err) {
				return errors.New("目标已存在，未覆盖")
			}
			dst, e := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if e != nil {
				return e
			}
			copied, e := digest(ctx, f.Name(), dst, buf)
			if e == nil {
				e = dst.Sync()
			}
			if closeErr := dst.Close(); e == nil {
				e = closeErr
			}
			if e == nil && byDate && v.Fallback {
				e = os.Chtimes(target, v.Captured, v.Captured)
			}
			if e != nil || copied != v.ID {
				os.Remove(target)
				if e != nil {
					return e
				}
				return errors.New("副本校验失败")
			}
		}
		// 从最终路径回读一次，确认目标介质上的内容与索引一致
		check, err := digest(ctx, target, nil, buf)
		if err != nil {
			return err
		}
		if check != v.ID {
			return errors.New("目标介质校验失败，未关联副本")
		}
		if err := record(v, target); err != nil {
			return err
		}
		r.Added++
		return nil
	}
	for _, v := range a.Ordered() {
		if ctx.Err() != nil {
			break
		}
		r.Current = v.Name()
		if time.Since(last) > 120*time.Millisecond {
			progress(Report{Total: r.Total, Done: r.Done, Current: r.Current, Added: r.Added})
			last = time.Now()
		}
		err := copyOne(v)
		if ctx.Err() != nil {
			break
		}
		if err != nil {
			r.failure(v.Name(), err)
		}
		r.Done++
	}
	return r, dir, ctx.Err()
}
