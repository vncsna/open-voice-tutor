//go:build darwin && cgo

#import <Foundation/Foundation.h>
#import <AppKit/AppKit.h>
#import <AVFoundation/AVFoundation.h>
#import <CoreGraphics/CoreGraphics.h>
#import <ScreenCaptureKit/ScreenCaptureKit.h>
#include <stdlib.h>
#include <stdio.h>

int vt_capture_mac(int active, unsigned char **pixels, int *width, int *height, char *err, int errlen) {
 @autoreleasepool {
  if (!CGPreflightScreenCaptureAccess() && !CGRequestScreenCaptureAccess()) {
   snprintf(err, errlen, "Screen Recording permission denied; enable Voice Tutor in System Settings"); return 1;
  }
  dispatch_semaphore_t sem = dispatch_semaphore_create(0);
  __block SCShareableContent *content = nil;
  __block NSError *failure = nil;
  [SCShareableContent getShareableContentExcludingDesktopWindows:YES onScreenWindowsOnly:YES completionHandler:^(SCShareableContent *c, NSError *e) {
   content = [c retain]; failure = [e retain]; dispatch_semaphore_signal(sem);
  }];
  if (dispatch_semaphore_wait(sem, dispatch_time(DISPATCH_TIME_NOW, 20*NSEC_PER_SEC))) {
   snprintf(err, errlen, "Timed out enumerating screens"); return 1;
  }
  if (!content) {
   snprintf(err, errlen, "%s", failure ? [[failure localizedDescription] UTF8String] : "No shareable content");
   [failure release]; return 1;
  }
  SCContentFilter *filter = nil;
  if (active) {
   pid_t pid = [[[NSWorkspace sharedWorkspace] frontmostApplication] processIdentifier];
   for (SCWindow *window in content.windows) {
    if (window.owningApplication.processID == pid && window.windowLayer == 0) {
     filter = [[SCContentFilter alloc] initWithDesktopIndependentWindow:window]; break;
    }
   }
  } else {
   for (SCDisplay *display in content.displays) {
    if (display.displayID == CGMainDisplayID()) {
     filter = [[SCContentFilter alloc] initWithDisplay:display excludingWindows:@[]]; break;
    }
   }
  }
  if (!filter) { [content release]; [failure release]; snprintf(err, errlen, "Requested display or window unavailable"); return 1; }
  SCStreamConfiguration *config = [[SCStreamConfiguration alloc] init];
  CGRect rect = filter.contentRect;
  CGFloat scale = filter.pointPixelScale;
  config.width = (size_t)(rect.size.width * scale);
  config.height = (size_t)(rect.size.height * scale);
  config.showsCursor = NO;
  __block CGImageRef shot = NULL;
  [SCScreenshotManager captureImageWithFilter:filter configuration:config completionHandler:^(CGImageRef image, NSError *e) {
   if (image) shot = CGImageRetain(image);
   failure = [e retain]; dispatch_semaphore_signal(sem);
  }];
  if (dispatch_semaphore_wait(sem, dispatch_time(DISPATCH_TIME_NOW, 20*NSEC_PER_SEC))) {
   snprintf(err, errlen, "Timed out capturing screen");
   [config release]; [filter release]; [content release]; return 1;
  }
  [config release]; [filter release]; [content release];
  if (!shot) {
   snprintf(err, errlen, "%s", failure ? [[failure localizedDescription] UTF8String] : "Capture failed");
   [failure release]; return 1;
  }
  size_t w = CGImageGetWidth(shot), h = CGImageGetHeight(shot);
  if (!w || !h || w > 16384 || h > 16384) { CGImageRelease(shot); [failure release]; snprintf(err, errlen, "Invalid dimensions"); return 1; }
  unsigned char *buf = calloc(w*h, 4);
  CGColorSpaceRef color = CGColorSpaceCreateDeviceRGB();
  CGContextRef ctx = buf ? CGBitmapContextCreate(buf, w, h, 8, w*4, color, kCGImageAlphaPremultipliedLast | kCGBitmapByteOrder32Big) : NULL;
  CGColorSpaceRelease(color);
  if (!ctx) { free(buf); CGImageRelease(shot); [failure release]; snprintf(err, errlen, "Cannot allocate image"); return 1; }
  CGContextDrawImage(ctx, CGRectMake(0,0,w,h), shot);
  CGContextRelease(ctx); CGImageRelease(shot); [failure release];
  *pixels = buf; *width = (int)w; *height = (int)h; return 0;
 }
}

int vt_microphone_permission(void) {
 @autoreleasepool {
  AVAuthorizationStatus status = [AVCaptureDevice authorizationStatusForMediaType:AVMediaTypeAudio];
  if (status == AVAuthorizationStatusAuthorized) return 0;
  if (status != AVAuthorizationStatusNotDetermined) return 1;
  dispatch_semaphore_t sem = dispatch_semaphore_create(0);
  __block BOOL allowed = NO;
  [AVCaptureDevice requestAccessForMediaType:AVMediaTypeAudio completionHandler:^(BOOL granted) {
   allowed = granted; dispatch_semaphore_signal(sem);
  }];
  if (dispatch_semaphore_wait(sem, dispatch_time(DISPATCH_TIME_NOW, 30*NSEC_PER_SEC))) return 1;
  return allowed ? 0 : 1;
 }
}
