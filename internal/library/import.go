package library

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	d "github.com/num-scope/frametrail/internal/desktop"
	"github.com/num-scope/frametrail/internal/media"
)

// MaxItems 限制单批候选文件数，以及单个相册内的素材数和补导路径数
const MaxItems = 50000

// Report 汇总一次导入、校验或归档任务的进度、失败明细和已核验的归档位置
type Report struct {
	Total, Done, Added, Same, Skipped, Failed int
	Current                                   string
	Problems                                  []string
	Verified                                  map[string]Location
}

// failure 累计所有失败项，仅保留前 100 条明细以限制大批量错误占用的内存
func (r *Report) failure(path string, err error) {
	r.Failed++
	if len(r.Problems) < 100 {
		r.Problems = append(r.Problems, fmt.Sprintf("%s · %v", path, err))
	}
}

// Job 保存导入后的相册和处理报告，SaveErr 非空时内存中的相册可能尚未完整写入磁盘
type Job struct {
	Album   Album
	Report  Report
	SaveErr error
}

// candidate 记录候选文件及其分组目录，单独选中的文件使用其所在目录作为来源
type candidate struct {
	path, root string
	movie      bool
}

// supported 按扩展名初筛素材并标记视频，具体格式能否解码取决于当前平台
func supported(path string) (ok, movie bool) {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".jpg", ".jpeg", ".heic", ".heif", ".png", ".tiff", ".tif", ".avif", ".webp", ".dng", ".gif", ".bmp", ".cr2", ".cr3", ".nef", ".arw", ".raf", ".rw2":
		return true, false
	case ".mov", ".mp4", ".m4v", ".avi", ".mts", ".mpg", ".mpeg":
		return true, true
	}
	return false, false
}

// enumerate 遍历指定路径并按绝对路径去重，跳过隐藏子项、应用包、照片图库和符号链接
//
// 单个路径的访问错误计入报告，取消或超出单批上限时终止遍历
func enumerate(ctx context.Context, roots []string, r *Report) ([]candidate, error) {
	var files []candidate
	seen := map[string]bool{}
	for _, root := range roots {
		abs, err := filepath.Abs(root)
		if err != nil {
			r.failure(root, err)
			continue
		}
		err = filepath.WalkDir(abs, func(path string, item fs.DirEntry, err error) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil {
				r.failure(path, err)
				return nil
			}
			if path != abs && strings.HasPrefix(item.Name(), ".") {
				if item.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			if item.IsDir() {
				switch strings.ToLower(filepath.Ext(path)) {
				case ".app", ".photoslibrary", ".photolibrary", ".bundle":
					return fs.SkipDir
				}
				return nil
			}
			if !item.Type().IsRegular() || seen[path] {
				return nil
			}
			ok, movie := supported(path)
			if !ok {
				return nil
			}
			if len(files) >= MaxItems {
				return fmt.Errorf("单批不能超过 %d 个文件", MaxItems)
			}
			folder := abs
			if path == abs {
				folder = filepath.Dir(abs)
			}
			seen[path] = true
			files = append(files, candidate{path, folder, movie})
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	r.Total = len(files)
	return files, nil
}

// reader 在普通读取器上附加任务上下文，以便在分块读取期间响应取消
type reader struct {
	ctx context.Context
	r   io.Reader
}

// Read 每次读取前先检查取消状态，已开始的底层读取仍由原读取器完成
func (r reader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

// digest 分块计算文件的 SHA-256 摘要，提供 dst 时将同一批字节同时写入副本
func digest(ctx context.Context, path string, dst io.Writer, buf []byte) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	var w io.Writer = h
	if dst != nil {
		w = io.MultiWriter(h, dst)
	}
	if _, err = io.CopyBuffer(w, reader{ctx, f}, buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// Import 在相册副本上增量导入素材，按文件内容合并路径，并分批保存已完成的工作
//
// progress 接收限频的进度快照，取消或出错时仍需检查返回的 Job 和 SaveErr
func (s Store) Import(ctx context.Context, initial Album, roots []string, progress func(Report)) (Job, error) {
	job := Job{Album: initial.Clone()}
	a, r := &job.Album, &job.Report
	// 先保存用户选定的路径，即使在扫描目录或读取第一段大视频时取消，也能继续补导
	initialInputs := len(a.Inputs)
	seen := make(map[string]bool, initialInputs)
	for _, in := range a.Inputs {
		seen[in.Path] = true
	}
	for _, root := range roots {
		if ctx.Err() != nil {
			break
		}
		path, err := filepath.Abs(root)
		if err != nil || seen[path] {
			continue
		}
		st, err := os.Lstat(path)
		if err != nil {
			continue
		}
		ok, _ := supported(path)
		if !st.IsDir() && (!st.Mode().IsRegular() || !ok) {
			continue
		}
		a.Inputs = append(a.Inputs, Input{Path: path, Folder: st.IsDir()})
		seen[path] = true
	}
	if len(a.Inputs) != initialInputs {
		if len(a.Inputs) > MaxItems {
			a.Inputs = a.Inputs[:initialInputs]
			return job, errors.New("记录的来源路径超过 50000 条，请先移除不用的路径")
		}
		if err := s.Save(*a); err != nil {
			job.SaveErr = err
			return job, err
		}
	}
	files, err := enumerate(ctx, roots, r)
	if err != nil {
		return job, err
	}
	if len(files) == 0 {
		return job, errors.New("没有可导入的照片或视频")
	}
	if err = os.MkdirAll(filepath.Join(s.Root, "previews", a.ID), 0700); err != nil {
		return job, err
	}
	// known 用文件属性快速跳过未变化的路径，byHash 用完整摘要合并不同路径下的相同内容
	byHash := make(map[string]int, len(a.Items))
	known := map[Location]string{}
	for i, v := range a.Items {
		byHash[v.ID] = i
		for _, f := range v.Files {
			known[f] = v.ID
		}
	}
	buf := make([]byte, 512<<10)
	var lastProgress time.Time
	lastSave := time.Now()
	changed := 0
	// 已有记录缺少缩略图时仍需处理该文件，以便补回缓存而不重复添加素材
	add := func(in candidate) error {
		st, err := os.Lstat(in.path)
		if err != nil {
			return err
		}
		if !st.Mode().IsRegular() {
			return errors.New("文件类型发生变化")
		}
		loc := Location{in.path, st.Size(), st.ModTime().UnixNano()}
		if id := known[loc]; id != "" {
			if _, err = os.Stat(s.Thumb(a.ID, id)); err == nil {
				r.Skipped++
				return nil
			}
		}
		id, err := digest(ctx, in.path, nil, buf)
		if err != nil {
			return err
		}
		// 大文件在计算摘要或解码期间可能被替换，两次耗时操作后都要重新核对文件属性
		if !loc.Matches() {
			return errors.New("读取时文件发生变化")
		}
		if j, ok := byHash[id]; ok {
			item := &a.Items[j]
			if known[loc] == "" {
				if index := slices.IndexFunc(item.Files, func(v Location) bool { return v.Path == loc.Path }); index >= 0 {
					item.Files[index] = loc
				} else {
					item.Files = append(item.Files, loc)
				}
				known[loc] = id
				changed++
				r.Same++
			} else {
				r.Skipped++
			}
			if _, err = os.Stat(s.Thumb(a.ID, id)); err != nil {
				info, e := media.Inspect(in.path, in.movie, 440)
				if e == nil && len(info.JPEG) > 0 {
					return d.Atomic(s.Thumb(a.ID, id), info.JPEG)
				}
			}
			return nil
		}
		if len(a.Items) >= MaxItems {
			return errors.New("该相册已达 50000 项上限")
		}
		meta, err := media.Inspect(in.path, in.movie, 440)
		if err != nil {
			return err
		}
		if !loc.Matches() {
			return errors.New("处理时文件发生变化")
		}
		v := Item{ID: id, Movie: in.movie, Files: []Location{loc}, Width: meta.W, Height: meta.H, Duration: meta.Duration, Captured: meta.Taken, Visual: meta.Fingerprint}
		if v.Captured.IsZero() {
			v.Captured = st.ModTime()
			v.Fallback = true
		}
		// 用路径中不允许出现的空字节分隔目录和相机型号，避免不同组合拼出相同的来源键
		v.Source = in.root + "\x00" + meta.Camera
		if len(meta.JPEG) > 0 {
			if err = d.Atomic(s.Thumb(a.ID, id), meta.JPEG); err != nil {
				return err
			}
		}
		if _, ok := a.Tracks[v.Source]; !ok {
			name := filepath.Base(in.root)
			if meta.Camera != "" {
				name += " · " + meta.Camera
			}
			for _, track := range a.Tracks {
				if track.Label == name && track.Folder != in.root {
					name = filepath.Base(filepath.Dir(in.root)) + "/" + name
					break
				}
			}
			if len([]rune(name)) > 80 {
				name = string([]rune(name)[:79]) + "…"
			}
			a.Tracks[v.Source] = Track{Folder: in.root, Label: name}
		}
		known[loc] = id
		byHash[id] = len(a.Items)
		a.Items = append(a.Items, v)
		r.Added++
		changed++
		return nil
	}
	for _, f := range files {
		if ctx.Err() != nil {
			break
		}
		r.Current = filepath.Base(f.path)
		if time.Since(lastProgress) > 100*time.Millisecond {
			progress(Report{Total: r.Total, Done: r.Done, Current: r.Current, Added: r.Added})
			lastProgress = time.Now()
		}
		err = add(f)
		if ctx.Err() != nil {
			break
		}
		if err != nil {
			r.failure(f.path, err)
		}
		r.Done++
		// 批次大或单项耗时长时都要保存进度，避免每处理一项就重写整个相册
		if changed > 0 && (changed >= 250 || time.Since(lastSave) > 4*time.Second) {
			if err = s.Save(*a); err != nil {
				job.SaveErr = err
				return job, err
			}
			changed = 0
			lastSave = time.Now()
		}
	}
	if changed > 0 {
		if err = s.Save(*a); err != nil {
			job.SaveErr = err
			return job, err
		}
	}
	return job, ctx.Err()
}
