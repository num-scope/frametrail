package media

/*
#cgo CFLAGS: -x objective-c -fobjc-arc -Wno-deprecated-declarations
#cgo LDFLAGS: -framework Foundation -framework AVFoundation -framework CoreMedia -framework CoreGraphics -framework ImageIO
#include "bridge.h"
*/
import "C"
import (
	"fmt"
	"strings"
	"time"
	"unsafe"
)

// inspectAt 调用 macOS 原生解码器读取元数据和预览，将结果复制到 Go 内存后释放原生缓冲区
func inspectAt(path string, movie bool, size int, at time.Duration) (Info, error) {
	p := C.CString(path)
	defer C.free(unsafe.Pointer(p))
	var native C.Details
	kind := 0
	if movie {
		kind = 1
	}
	ok := C.inspect_file(p, C.int(kind), C.int(size), C.double(at.Seconds()), &native)
	// 原生解码失败前可能已分配部分字段，因此在检查返回码之前登记释放操作
	defer C.free(unsafe.Pointer(native.camera))
	defer C.free(unsafe.Pointer(native.stamp))
	defer C.free(native.jpeg)
	if ok == 0 {
		return Info{}, fmt.Errorf("无法解码媒体")
	}
	info := Info{Camera: strings.TrimSpace(C.GoString(native.camera)), W: int(native.width), H: int(native.height), Duration: time.Duration(float64(native.duration) * 1e9), Fingerprint: uint64(native.fingerprint)}
	if len(info.Camera) > 256 {
		info.Camera = ""
	}
	if native.created != 0 {
		info.Taken = time.UnixMilli(int64(float64(native.created) * 1000))
	}
	if stamp := C.GoString(native.stamp); stamp != "" {
		// 优先采用 EXIF 自带的时区，缺少时区时按本机时间解释
		for _, layout := range []string{"2006:01:02 15:04:05Z07:00", "2006:01:02 15:04:05"} {
			if t, err := time.ParseInLocation(layout, stamp, time.Local); err == nil {
				info.Taken = t
				break
			}
		}
	}
	if native.length > 0 {
		info.JPEG = C.GoBytes(native.jpeg, C.int(native.length))
	}
	return info, nil
}

// readEnergy 通过 AVFoundation 提取音轨开头最多 120 秒的能量，每个采样点覆盖 10 毫秒
func readEnergy(path string) ([]float32, error) {
	data := make([]float32, 12000)
	p := C.CString(path)
	defer C.free(unsafe.Pointer(p))
	n := int(C.envelope(p, (*C.float)(&data[0]), C.int(len(data))))
	if n <= 0 {
		return nil, fmt.Errorf("无音轨或无法解码音频")
	}
	return data[:n], nil
}
