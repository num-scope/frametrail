package library

import (
	"context"
	"fmt"
	"os"
	"slices"
	"time"
)

// WithCopies 将已校验的副本按素材编号并入相册副本，同路径更新记录，新路径排在原件之后
func (a Album) WithCopies(copies map[string]Location) Album {
	out := a.Clone()
	for i := range out.Items {
		v := &out.Items[i]
		link, ok := copies[v.ID]
		if !ok {
			continue
		}
		j := slices.IndexFunc(v.Files, func(f Location) bool { return f.Path == link.Path })
		if j < 0 {
			v.Files = append(v.Files, link)
		} else {
			v.Files[j] = link
		}
	}
	return out
}

// Rescan 只补导已记录且类型未变的路径，把离线或类型变更的来源计入失败报告
func (s Store) Rescan(ctx context.Context, album Album, progress func(Report)) (Job, error) {
	paths := make([]string, 0, len(album.Inputs))
	var unavailable []string
	for _, in := range album.Inputs {
		if ctx.Err() != nil {
			return Job{Album: album}, ctx.Err()
		}
		st, err := os.Lstat(in.Path)
		if err != nil || st.IsDir() != in.Folder || (!in.Folder && !st.Mode().IsRegular()) {
			unavailable = append(unavailable, in.Path)
			continue
		}
		paths = append(paths, in.Path)
	}
	job, err := s.Import(ctx, album, paths, progress)
	for _, path := range unavailable {
		job.Report.failure(path, fmt.Errorf("来源离线、类型变更或没有访问权限"))
	}
	return job, err
}

// Audit 逐项查找内容摘要与索引一致的可用文件，返回缺少有效副本的素材编号集合
//
// 取消时仅返回已检查的部分，调用方需先检查错误再更新筛选结果
func (a Album) Audit(ctx context.Context, progress func(Report)) (Report, map[string]bool, error) {
	r := Report{Total: len(a.Items)}
	missing := map[string]bool{}
	var last time.Time
	buf := make([]byte, 512<<10)
	for _, v := range a.Items {
		if err := ctx.Err(); err != nil {
			return r, missing, err
		}
		r.Current = v.Name()
		if time.Since(last) > 120*time.Millisecond {
			progress(Report{Total: r.Total, Done: r.Done, Current: r.Current})
			last = time.Now()
		}
		ok := false
		for _, f := range v.Files {
			if !f.Matches() {
				continue
			}
			id, e := digest(ctx, f.Path, nil, buf)
			if e == nil && id == v.ID && f.Matches() {
				ok = true
				break
			}
		}
		if err := ctx.Err(); err != nil {
			return r, missing, err
		}
		if ok {
			r.Skipped++
		} else {
			missing[v.ID] = true
			r.failure(v.Name(), fmt.Errorf("%s · 原件离线、已变更或校验不符", a.Tracks[v.Source].Label))
		}
		r.Done++
	}
	return r, missing, nil
}
