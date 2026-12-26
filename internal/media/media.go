// Package media 封装各平台的本地媒体解码、缩略图生成和声音校时
package media

import (
	"fmt"
	"time"
)

// Info 汇总媒体元数据和预览，Taken 为零值时由导入层标记并采用文件修改时间
type Info struct {
	Camera      string
	Taken       time.Time
	W, H        int
	Duration    time.Duration
	Fingerprint uint64
	JPEG        []byte
}

// Inspect 读取照片或视频的元数据，并尝试生成长边不超过 size 像素的 JPEG 预览
func Inspect(path string, movie bool, size int) (Info, error) {
	return inspectAt(path, movie, size, 0)
}

// Frame 提取视频中靠近 at 的静帧并限制预览尺寸，未生成 JPEG 时返回错误
func Frame(path string, at time.Duration, size int) ([]byte, error) {
	info, err := inspectAt(path, true, size, at)
	if err == nil && len(info.JPEG) == 0 {
		err = fmt.Errorf("未生成静帧")
	}
	return info.JPEG, err
}
