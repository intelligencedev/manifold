#import <AVFoundation/AVFoundation.h>
#import <Foundation/Foundation.h>

int ManifoldRequestMicrophoneAccess(void) {
  @autoreleasepool {
    if (@available(macOS 10.14, *)) {
      AVAuthorizationStatus status =
          [AVCaptureDevice authorizationStatusForMediaType:AVMediaTypeAudio];
      if (status == AVAuthorizationStatusAuthorized) {
        return 1;
      }
      if (status == AVAuthorizationStatusDenied ||
          status == AVAuthorizationStatusRestricted) {
        return 0;
      }

      dispatch_semaphore_t completed = dispatch_semaphore_create(0);
      __block BOOL granted = NO;
      [AVCaptureDevice
          requestAccessForMediaType:AVMediaTypeAudio
                       completionHandler:^(BOOL didGrant) {
                         granted = didGrant;
                         dispatch_semaphore_signal(completed);
                       }];
      dispatch_semaphore_wait(completed, DISPATCH_TIME_FOREVER);
      return granted ? 1 : 0;
    }
    return 0;
  }
}
