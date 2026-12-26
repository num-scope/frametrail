#include <stdint.h>
#include <stdlib.h>

// Details 由调用方清零，非空的 camera、stamp 和 jpeg 均由调用方通过 free 释放
typedef struct {
 char *camera;
 char *stamp;
 double created;
 double duration;
 int width, height;
 void *jpeg;
 size_t length;
 uint64_t fingerprint;
} Details;

// inspect_file 读取媒体信息，bound 为预览长边像素上限，position 为视频内的秒数
// 返回 1 表示读取成功，失败返回 0，调用方仍需释放已分配的字段
int inspect_file(const char *file,int is_movie,int bound,double position,Details *out);

// envelope 向已清零的 data 写入最多 limit 个 10 毫秒能量值，返回有效长度，失败返回负数
int envelope(const char *file,float *data,int limit);
