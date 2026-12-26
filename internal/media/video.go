//go:build windows || linux

package media

import (
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"io"
	"os"
	"time"

	"github.com/egoist/mygo/audio"
	_ "github.com/egoist/mygo/audio/aac"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/video"
)

// movieFrame 在 Windows 和 Linux 上读取指定时刻的视频帧，按帧的色彩矩阵和量化范围生成预览
func movieFrame(path string, size int, at time.Duration) (Info, error) {
	reader, err := video.NewReader(path, video.ReaderOptions{Software: true})
	if err != nil {
		return Info{}, fmt.Errorf("无法打开视频，请检查系统解码器：%w", err)
	}
	defer reader.Close()
	w, h := reader.Size()
	if w <= 0 || h <= 0 || w > 100000000/h {
		return Info{}, errors.New("视频尺寸超出限制")
	}
	info := Info{W: w, H: h, Duration: reader.Duration(), Taken: movieDate(path)}
	frame, _, err := reader.Frame(at)
	if err != nil {
		return Info{}, err
	}
	if edge := max(w, h); edge > size {
		w, h = max(1, w*size/edge), max(1, h*size/edge)
	}
	// 按预览尺寸直接采样 NV12 平面，避免为完整视频帧额外分配一份 RGBA 缓冲区
	thumb := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		v := y * frame.Height / h
		for x := range w {
			u := x * frame.Width / w
			l := float64(frame.Planes[0][v*frame.Strides[0]+u])
			i := (v/2)*frame.Strides[1] + (u/2)*2
			cb, cr := float64(frame.Planes[1][i])-128, float64(frame.Planes[1][i+1])-128
			if !frame.FullRange {
				l = (l - 16) * 255 / 219
				cb *= 255.0 / 224
				cr *= 255.0 / 224
			}
			kr, kb := 0.299, 0.114
			switch frame.Matrix {
			case ui.BT709:
				kr, kb = 0.2126, 0.0722
			case ui.BT2020:
				kr, kb = 0.2627, 0.0593
			}
			r, b := l+2*(1-kr)*cr, l+2*(1-kb)*cb
			g := (l - kr*r - kb*b) / (1 - kr - kb)
			clamp := func(c float64) uint8 { return uint8(max(0, min(255, c+0.5))) }
			thumb.SetRGBA(x, y, color.RGBA{R: clamp(r), G: clamp(g), B: clamp(b), A: 255})
		}
	}
	return preview(info, thumb)
}

// movieDate 只读取 MP4 或 MOV 的 moov/mvhd 创建时间，跳过媒体数据
//
// 文件结构异常或时间无效时返回零值，让导入层明确标记时间来源
func movieDate(path string) time.Time {
	f, err := os.Open(path)
	if err != nil {
		return time.Time{}
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return time.Time{}
	}
	order := binary.BigEndian
	offset, end := int64(0), st.Size()
	var b [16]byte
	for _, want := range []string{"moov", "mvhd"} {
		found := false
		for n := 0; n < 4096 && end-offset >= 8; n++ {
			if _, err = f.ReadAt(b[:8], offset); err != nil {
				return time.Time{}
			}
			kind := string(b[4:8])
			length, header := int64(order.Uint32(b[:4])), int64(8)
			if length == 1 {
				if _, err = f.ReadAt(b[:8], offset+8); err != nil {
					return time.Time{}
				}
				length, header = int64(order.Uint64(b[:8])), 16
			} else if length == 0 {
				length = end - offset
			}
			if length < header || length > end-offset {
				return time.Time{}
			}
			if kind == want {
				end = offset + length
				offset += header
				found = true
				break
			}
			offset += length
		}
		if !found {
			return time.Time{}
		}
	}
	if end-offset < 12 {
		return time.Time{}
	}
	if _, err = f.ReadAt(b[:12], offset); err != nil {
		return time.Time{}
	}
	seconds := order.Uint64(b[4:12])
	if b[0] == 0 {
		seconds = uint64(order.Uint32(b[4:8]))
	} else if b[0] != 1 {
		return time.Time{}
	}
	// 容器时间从 1904 年起算，换算为 Unix 时间时需扣除两种纪元之间的秒数
	const epoch = 2082844800
	if seconds <= epoch || seconds > epoch+253402300799 {
		return time.Time{}
	}
	return time.Unix(int64(seconds)-epoch, 0)
}

// readEnergy 解码音轨开头最多 120 秒，按 10 毫秒分组并对各声道的平方能量取平均值
func readEnergy(path string) ([]float32, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	decoder, _, err := audio.NewDecoder(f)
	if err != nil {
		return nil, fmt.Errorf("无可用音轨或解码器：%w", err)
	}
	if closer, ok := decoder.(io.Closer); ok {
		defer closer.Close()
	}
	rate, channels := decoder.SampleRate(), decoder.Channels()
	if rate < 100 || rate > 768000 || channels < 1 || channels > 32 {
		return nil, errors.New("无效的音轨参数")
	}
	data := make([]float32, 12000)
	samples := make([]float32, 4096*channels)
	frames := 0
	for frames < rate*120 {
		n, err := decoder.Read(samples)
		for i := 0; i < n/channels && frames < rate*120; i++ {
			var sum float32
			for _, v := range samples[i*channels : (i+1)*channels] {
				sum += v * v
			}
			data[frames*100/rate] += sum * 100 / float32(rate*channels)
			frames++
		}
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, err
		}
		if n == 0 || err != nil {
			break
		}
	}
	if frames == 0 {
		return nil, errors.New("未读取到音频")
	}
	return data[:(frames*100+rate-1)/rate], nil
}
