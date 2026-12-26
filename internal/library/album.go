// Package library 管理相册索引、来源校时和归档副本，通过路径引用原件
package library

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/bits"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	d "github.com/num-scope/frametrail/internal/desktop"
)

// Location 记录文件路径、字节数和纳秒级修改时间，用于快速识别文件变化
type Location struct {
	Path            string
	Bytes, Modified int64
}

// Matches 检查路径是否仍指向大小和修改时间均相符的普通文件，内容校验由 Audit 完成
func (l Location) Matches() bool {
	info, err := os.Lstat(l.Path)
	return err == nil && info.Mode().IsRegular() && info.Size() == l.Bytes && info.ModTime().UnixNano() == l.Modified
}

// Item 代表一份按内容去重的素材，Files 按查找顺序保存原件和副本的位置
type Item struct {
	// ID 是文件内容的 SHA-256 摘要，Source 是用于分组校时的来源键
	ID, Source string
	Files      []Location
	Captured   time.Time
	// 缺少拍摄时间时用文件修改时间暂排，此类素材不参与自动校时和多视角匹配
	Fallback      bool
	Movie         bool
	Width, Height int
	Duration      time.Duration
	Visual        uint64
}

// Path 按记录顺序返回首个通过文件属性检查的路径，全部失效时返回空字符串
func (v Item) Path() string {
	for _, f := range v.Files {
		if f.Matches() {
			return f.Path
		}
	}
	return ""
}

// Name 取首次记录的文件名作为显示名，切换到归档副本后仍沿用原名
func (v Item) Name() string { return filepath.Base(v.Files[0].Path) }

// Track 保存一个来源的目录、显示名称和整组素材共用的时间偏移
type Track struct {
	Label  string
	Folder string
	Offset time.Duration
}

// Input 保留用户明确选择的文件或目录，单文件补导的范围始终限于该文件
type Input struct {
	Path   string
	Folder bool
}

// Album 保存素材、校时设置和补导路径，素材顺序沿用导入顺序
type Album struct {
	ID, Name string
	Items    []Item
	Tracks   map[string]Track
	Inputs   []Input
}

// Store 以 Root 为根目录管理相册列表、各相册的索引文件和预览缓存
type Store struct{ Root string }

// New 创建带随机编号的空相册，调用方负责保存并将其加入相册列表
func New(name string) Album {
	var key [12]byte
	rand.Read(key[:])
	return Album{ID: hex.EncodeToString(key[:]), Name: name, Tracks: map[string]Track{}}
}

// Clone 复制相册及可变的路径列表、素材切片和来源映射，供后台任务或撤销操作独立使用
func (a Album) Clone() Album {
	b := a
	b.Inputs = slices.Clone(a.Inputs)
	b.Items = slices.Clone(a.Items)
	for i := range b.Items {
		b.Items[i].Files = slices.Clone(b.Items[i].Files)
	}
	b.Tracks = make(map[string]Track, len(a.Tracks))
	for k, t := range a.Tracks {
		b.Tracks[k] = t
	}
	return b
}

// Time 将来源偏移加到素材的原始时间上，返回本地时区的校正时间
func (a Album) Time(v Item) time.Time { return v.Captured.Add(a.Tracks[v.Source].Offset).Local() }

// validID 校验标识符的长度和小写十六进制格式，避免将任意路径片段用作文件名
func validID(s string, n int) bool {
	if len(s) != n {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil && s == strings.ToLower(s)
}

// Save 校验相册编号、名称和编码后的索引大小，通过临时文件替换该相册的 JSON 索引
func (s Store) Save(a Album) error {
	if !validID(a.ID, 24) || a.Name == "" || utf8.RuneCountInString(a.Name) > 72 {
		return errors.New("相册名称或编号无效")
	}
	data, err := json.Marshal(a)
	if err != nil {
		return err
	}
	if len(data) > 192<<20 {
		return errors.New("相册索引超出 192 MB，请新建相册")
	}
	return d.Atomic(filepath.Join(s.Root, a.ID+".json"), data)
}

// Load 读取指定相册，校验编号、来源引用和文件记录后再交给调用方
func (s Store) Load(id string) (Album, error) {
	var a Album
	if !validID(id, 24) {
		return a, errors.New("无效相册")
	}
	data, err := d.Read(filepath.Join(s.Root, id+".json"), 192<<20)
	if err != nil {
		return a, err
	}
	if err = json.Unmarshal(data, &a); err != nil {
		return a, err
	}
	if a.ID != id || a.Name == "" || a.Tracks == nil {
		return a, errors.New("相册索引损坏")
	}
	for _, input := range a.Inputs {
		if !filepath.IsAbs(input.Path) {
			return a, errors.New("来源路径无效")
		}
	}
	for _, v := range a.Items {
		if _, ok := a.Tracks[v.Source]; !ok || !validID(v.ID, 64) || len(v.Files) < 1 {
			return a, errors.New("文件索引损坏")
		}
	}
	return a, nil
}

// Thumb 按相册编号和素材内容摘要定位 JPEG 缓存，同名的不同素材各自拥有预览
func (s Store) Thumb(id, hash string) string {
	return filepath.Join(s.Root, "previews", id, hash+".jpg")
}

// Summary 提供相册列表所需的编号和名称，切换前无需加载全部素材
type Summary struct{ ID, Name string }

// Index 记录相册列表及上次选中的相册编号
type Index struct {
	Active string
	Albums []Summary
}

// Open 读取相册列表，首次使用时若索引文件尚不存在则返回空列表
func (s Store) Open() (Index, error) {
	var idx Index
	data, err := d.Read(filepath.Join(s.Root, "index.json"), 1<<20)
	if errors.Is(err, os.ErrNotExist) {
		return idx, nil
	}
	if err != nil {
		return idx, err
	}
	if err = json.Unmarshal(data, &idx); err != nil {
		return idx, err
	}
	return idx, nil
}

// Write 将相册列表与当前相册编号一并写入 index.json
func (s Store) Write(idx Index) error { return d.Save(filepath.Join(s.Root, "index.json"), idx) }

// Ordered 按校正时间稳定排序并返回新的素材切片，同一时刻的素材保留导入顺序
func (a Album) Ordered() []Item {
	out := slices.Clone(a.Items)
	slices.SortStableFunc(out, func(x, y Item) int { return a.Time(x).Compare(a.Time(y)) })
	return out
}

// Neighbors 在按校正时间升序排列的素材中标记相似照片，仅比较前 5 秒内最多 48 项
//
// 结果用于筛选候选画面，导入去重仍以文件内容为准
func (a Album) Neighbors(sorted []Item) map[string]bool {
	near := map[string]bool{}
	for i, v := range sorted {
		if v.Movie || v.Visual == 0 || v.Fallback {
			continue
		}
		for j := i - 1; j >= 0 && i-j <= 48; j-- {
			u := sorted[j]
			if a.Time(v).Sub(a.Time(u)) > 5*time.Second {
				break
			}
			if u.Movie || u.Visual == 0 || u.Fallback {
				continue
			}
			if bits.OnesCount64(u.Visual^v.Visual) <= 7 {
				near[v.ID] = true
				near[u.ID] = true
				break
			}
		}
	}
	return near
}

// Find 按内容摘要查找素材，第二个返回值表示该素材是否属于当前相册
func (a Album) Find(id string) (Item, bool) {
	for _, v := range a.Items {
		if v.ID == id {
			return v, true
		}
	}
	return Item{}, false
}

// Sources 按显示名称返回来源键，重名时以来源键作为次序依据
func (a Album) Sources() []string {
	keys := make([]string, 0, len(a.Tracks))
	for k := range a.Tracks {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(x, y string) int {
		if diff := strings.Compare(a.Tracks[x].Label, a.Tracks[y].Label); diff != 0 {
			return diff
		}
		return strings.Compare(x, y)
	})
	return keys
}

// OffsetAt 以 first 的校正时间为参照，计算 second 所在来源应使用的绝对偏移量
//
// lag 为正表示 second 更晚开始，使用其原始时间计算以免重复叠加旧偏移
func (a Album) OffsetAt(first, second Item, lag time.Duration) (time.Duration, error) {
	if first.Source == second.Source {
		return 0, errors.New("这是同一个来源，不能分别校时。可按不同文件夹重新归集")
	}
	delta := a.Time(first).Add(lag).Sub(second.Captured)
	if delta > 366*24*time.Hour || delta < -366*24*time.Hour {
		return 0, fmt.Errorf("设备时间相差超过一年，请先检查拍摄日期")
	}
	return delta, nil
}
