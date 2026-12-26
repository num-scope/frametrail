#import "bridge.h"
#import <Foundation/Foundation.h>
#import <AVFoundation/AVFoundation.h>
#import <ImageIO/ImageIO.h>
#import <CoreGraphics/CoreGraphics.h>

// thumbnail 用水平相邻像素的亮度差生成 64 位视觉指纹，并将 JPEG 复制到调用方持有的缓冲区
static void thumbnail(CGImageRef image, Details *out) {
 if (!image) return;
 uint8_t pixels[8][9] = {0};
 CGColorSpaceRef mono=CGColorSpaceCreateDeviceGray();
 CGContextRef ctx=CGBitmapContextCreate(pixels,9,8,8,9,mono,(CGBitmapInfo)kCGImageAlphaNone);
 CGColorSpaceRelease(mono);
 if (ctx) {
  CGContextSetInterpolationQuality(ctx,kCGInterpolationHigh);
  CGContextDrawImage(ctx,CGRectMake(0,0,9,8),image);
  for(int y=0;y<8;y++)for(int x=0;x<8;x++)
   out->fingerprint=(out->fingerprint<<1)|(pixels[y][x]>pixels[y][x+1]);
  CGContextRelease(ctx);
 }
 NSMutableData *bytes=[NSMutableData data];
 CGImageDestinationRef dest=CGImageDestinationCreateWithData((__bridge CFMutableDataRef)bytes,CFSTR("public.jpeg"),1,NULL);
 if(dest){
  CGImageDestinationAddImage(dest,image,(__bridge CFDictionaryRef)@{(__bridge NSString*)kCGImageDestinationLossyCompressionQuality:@0.83});
  if(CGImageDestinationFinalize(dest)){
   out->jpeg=malloc(bytes.length);
   if(out->jpeg){out->length=bytes.length;memcpy(out->jpeg,bytes.bytes,bytes.length);}
  }
  CFRelease(dest);
 }
}

// safe_string 复制非空字符串的 UTF-8 数据，最多保留 320 字节，无可用文本时返回 NULL
static char *safe_string(id value){
 if(![value isKindOfClass:NSString.class]||![value length])return NULL;
 const char *s=[value UTF8String]; return s?strndup(s,320):NULL;
}

// inspect_file 使用 AVFoundation 提取视频帧，使用 ImageIO 读取照片和 EXIF 元数据
// 视频可能只有元数据而没有可用的预览，调用方需单独检查 JPEG 长度
int inspect_file(const char *file,int movie,int bound,double position,Details *out){
 @autoreleasepool {
 @try{
  NSString *path=[NSString stringWithUTF8String:file];
  if(!path)return 0;
  NSURL *url=[NSURL fileURLWithPath:path];
  if(movie){
   AVURLAsset *asset=[AVURLAsset URLAssetWithURL:url options:nil];
   AVAssetTrack *track=[asset tracksWithMediaType:AVMediaTypeVideo].firstObject;
   if(!track)return 0;
   CGSize size=CGSizeApplyAffineTransform(track.naturalSize,track.preferredTransform);
   out->width=llround(fabs(size.width));
   out->height=llround(fabs(size.height));
   double secs=CMTimeGetSeconds(asset.duration);
   if(isfinite(secs)&&secs>0)out->duration=secs;
   NSDate *created=asset.creationDate.dateValue;
   if(created)out->created=created.timeIntervalSince1970;
   for (AVMetadataItem *m in asset.commonMetadata) {
    if([m.commonKey isEqual:AVMetadataCommonKeyModel]) {out->camera=safe_string(m.stringValue); break;}
   }
   AVAssetImageGenerator *gen=[AVAssetImageGenerator assetImageGeneratorWithAsset:asset];
   gen.appliesPreferredTrackTransform=YES;
   gen.maximumSize=CGSizeMake(bound,bound);
   if(position>0){
    gen.requestedTimeToleranceBefore=CMTimeMake(1,30);
    gen.requestedTimeToleranceAfter=CMTimeMake(1,30);
   }
   CMTime then=CMTimeMakeWithSeconds(MAX(0,position),60000);
   CGImageRef image=[gen copyCGImageAtTime:then actualTime:NULL error:NULL];
   if(image){thumbnail(image,out);CGImageRelease(image);}
   return 1;
  }
  CGImageSourceRef source=CGImageSourceCreateWithURL((__bridge CFURLRef)url,NULL);
  if(!source)return 0;
  NSDictionary *props=CFBridgingRelease(CGImageSourceCopyPropertiesAtIndex(source,0,NULL));
  NSDictionary *exif=props[(__bridge id)kCGImagePropertyExifDictionary];
  NSDictionary *tiff=props[(__bridge id)kCGImagePropertyTIFFDictionary];
  NSString *date=exif[(__bridge id)kCGImagePropertyExifDateTimeOriginal]?:exif[(__bridge id)kCGImagePropertyExifDateTimeDigitized]?:tiff[(__bridge id)kCGImagePropertyTIFFDateTime];
  id zone=exif[@"OffsetTimeOriginal"];
  id sub=exif[@"SubsecTimeOriginal"]?:exif[@"SubSecTimeOriginal"];
  if([date isKindOfClass:NSString.class] && date.length){
   if([sub isKindOfClass:NSString.class]&&[sub length])date=[NSString stringWithFormat:@"%@.%@",date,sub];
   if([zone isKindOfClass:NSString.class]&&[zone length])date=[date stringByAppendingString:zone];
   out->stamp=safe_string(date);
  }
  out->camera=safe_string(tiff[(__bridge id)kCGImagePropertyTIFFModel]);
  int w=[props[(__bridge id)kCGImagePropertyPixelWidth] intValue];
  int h=[props[(__bridge id)kCGImagePropertyPixelHeight] intValue];
  int rot=[props[(__bridge id)kCGImagePropertyOrientation] intValue];
  out->width=rot>=5?h:w;out->height=rot>=5?w:h;
  NSDictionary *options=@{(__bridge id)kCGImageSourceCreateThumbnailFromImageAlways:@YES,
    (__bridge id)kCGImageSourceCreateThumbnailWithTransform:@YES,
    (__bridge id)kCGImageSourceThumbnailMaxPixelSize:@(bound)};
  CGImageRef image=CGImageSourceCreateThumbnailAtIndex(source,0,(__bridge CFDictionaryRef)options);
  CFRelease(source);
  if(!image)return 0;
  thumbnail(image,out);
  CGImageRelease(image);
  return 1;
 }@catch(NSException *e){return 0;}
 }
}

// envelope 按音频样本的播放时间戳累加每 10 毫秒的能量，保留片头静音所占的时间
// 解码后的音频只在内存中处理，缺少音轨时返回 0
int envelope(const char *file,float *data,int limit){
 @autoreleasepool {
 @try{
  NSString *path=[NSString stringWithUTF8String:file];
  if(!path)return -1;
  AVURLAsset *asset=[AVURLAsset URLAssetWithURL:[NSURL fileURLWithPath:path] options:nil];
  AVAssetTrack *track=[asset tracksWithMediaType:AVMediaTypeAudio].firstObject;
  if(!track)return 0;
  NSDictionary *settings=@{AVFormatIDKey:@(kAudioFormatLinearPCM),
    AVLinearPCMBitDepthKey:@16,AVLinearPCMIsBigEndianKey:@NO,
    AVLinearPCMIsFloatKey:@NO,AVLinearPCMIsNonInterleaved:@NO};
  AVAssetReaderTrackOutput *output=[AVAssetReaderTrackOutput assetReaderTrackOutputWithTrack:track outputSettings:settings];
  AVAssetReader *reader=[[AVAssetReader alloc]initWithAsset:asset error:NULL];
  if(![reader canAddOutput:output])return -1;
  [reader addOutput:output];
  reader.timeRange=CMTimeRangeMake(kCMTimeZero,CMTimeMake(limit,100));
  if(![reader startReading])return -1;
  int count=0;
  while(count<limit){
   @autoreleasepool{
    CMSampleBufferRef s=[output copyNextSampleBuffer];
    if(!s)break;
    const AudioStreamBasicDescription *desc=CMAudioFormatDescriptionGetStreamBasicDescription(CMSampleBufferGetFormatDescription(s));
    CMBlockBufferRef block=CMSampleBufferGetDataBuffer(s);
    double pts=CMTimeGetSeconds(CMSampleBufferGetPresentationTimeStamp(s));
    if(block && desc && desc->mSampleRate>0 && desc->mChannelsPerFrame && isfinite(pts)){
     size_t bytes=CMBlockBufferGetDataLength(block);
     if(bytes>0 && bytes<128*1024*1024){
      int16_t *pcm=malloc(bytes);
      if(pcm&&CMBlockBufferCopyDataBytes(block,0,bytes,pcm)==kCMBlockBufferNoErr){
       const size_t ch=desc->mChannelsPerFrame;
       double frames=desc->mSampleRate;
       for(size_t k=0;k+ch<=bytes/2;k+=ch){
        // 按媒体时间定位采样点，避免将不连续的音频缓冲区直接拼接导致校时偏差
        int bucket=(int)floor((pts+(double)(k/ch)/frames)*100.0+0.000001);
        if(bucket<0||bucket>=limit)continue;
        double e=0;
        for(int c=0;c<ch;c++){double a=pcm[k+c]/32768.0; e+=a*a;}
        data[bucket]+=e*100/(frames*ch);
        if(count<bucket+1)count=bucket+1;
       }
      }
      free(pcm);
     }
    }
    CFRelease(s);
   }
  }
  [reader cancelReading];
  return count;
 }@catch(NSException *e){return -1;}
 }
}
