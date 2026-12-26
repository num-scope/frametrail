//go:build windows || linux

package media

import (
	"bytes"
	"fmt"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/bep/imagemeta"
	_ "golang.org/x/image/bmp"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/tiff"
	_ "golang.org/x/image/webp"
)

// inspectAt 在 Windows 和 Linux 上读取媒体，先限制照片像素总数，再缩放并按 EXIF 方向校正预览
//
// 视频由 movieFrame 提取指定位置的画面
func inspectAt(path string, movie bool, size int, at time.Duration) (Info, error) {
	if size < 1 || size > 4096 {
		return Info{}, fmt.Errorf("无效的预览尺寸")
	}
	if movie {
		return movieFrame(path, size, at)
	}
	f, err := os.Open(path)
	if err != nil {
		return Info{}, err
	}
	defer f.Close()
	cfg, format, err := image.DecodeConfig(f)
	if err != nil {
		return Info{}, fmt.Errorf("无法解码此照片格式：%w", err)
	}
	if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 100000000/cfg.Height {
		return Info{}, fmt.Errorf("照片尺寸超出限制")
	}
	info := Info{W: cfg.Width, H: cfg.Height}
	orientation := 1
	if kind := map[string]imagemeta.ImageFormat{"jpeg": imagemeta.JPEG, "tiff": imagemeta.TIFF, "png": imagemeta.PNG, "webp": imagemeta.WebP}[format]; kind != 0 {
		if _, err = f.Seek(0, 0); err != nil {
			return Info{}, err
		}
		var tags imagemeta.Tags
		// EXIF 损坏时仍尝试解码图像，缺失的拍摄时间由导入层处理
		_ = imagemeta.Decode(imagemeta.Options{R: f, ImageFormat: kind, Sources: imagemeta.EXIF,
			ShouldHandleTag: func(t imagemeta.TagInfo) bool {
				return t.Namespace == "IFD0" || strings.HasPrefix(t.Namespace, "IFD0/Exif")
			},
			HandleTag: func(t imagemeta.TagInfo) error { tags.Add(t); return nil }})
		info.Taken, _ = tags.GetDateTime()
		model, _ := tags.EXIF()["Model"].Value.(string)
		if len(model) <= 256 {
			info.Camera = strings.TrimSpace(model)
		}
		orientation, _ = strconv.Atoi(fmt.Sprint(tags.EXIF()["Orientation"].Value))
	}
	if _, err = f.Seek(0, 0); err != nil {
		return Info{}, err
	}
	source, _, err := image.Decode(f)
	if err != nil {
		return Info{}, err
	}
	w, h := info.W, info.H
	if edge := max(w, h); edge > size {
		w, h = max(1, w*size/edge), max(1, h*size/edge)
	}
	thumb := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.ApproxBiLinear.Scale(thumb, thumb.Bounds(), source, source.Bounds(), draw.Src, nil)
	if orientation >= 2 && orientation <= 8 {
		// 方向值 5 至 8 会交换两条轴，原图尺寸和缩略图尺寸都要同步调整
		if orientation >= 5 {
			w, h = h, w
			info.W, info.H = info.H, info.W
		}
		upright := image.NewRGBA(image.Rect(0, 0, w, h))
		for y := range h {
			for x := range w {
				u, v := x, y
				if orientation == 2 || orientation == 3 || orientation == 6 || orientation == 7 {
					u = w - 1 - x
				}
				if orientation == 3 || orientation == 4 || orientation == 7 || orientation == 8 {
					v = h - 1 - y
				}
				if orientation >= 5 {
					u, v = v, u
				}
				upright.SetRGBA(x, y, thumb.RGBAAt(u, v))
			}
		}
		thumb = upright
	}
	return preview(info, thumb)
}

// preview 将图像编码为 JPEG，并比较 9 × 8 灰度图中水平相邻的像素生成 64 位视觉指纹
func preview(info Info, src image.Image) (Info, error) {
	small := image.NewGray(image.Rect(0, 0, 9, 8))
	draw.CatmullRom.Scale(small, small.Bounds(), src, src.Bounds(), draw.Src, nil)
	for y := range 8 {
		for x := range 8 {
			info.Fingerprint <<= 1
			if small.GrayAt(x, y).Y > small.GrayAt(x+1, y).Y {
				info.Fingerprint++
			}
		}
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, src, &jpeg.Options{Quality: 83}); err != nil {
		return Info{}, err
	}
	info.JPEG = b.Bytes()
	return info, nil
}
