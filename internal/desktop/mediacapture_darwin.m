#import <AVFoundation/AVFoundation.h>
#import <Foundation/Foundation.h>
#import <WebKit/WebKit.h>
#import <objc/runtime.h>

// WKWebView asks its WKUIDelegate before granting getUserMedia. Wails'
// WailsContext declares the WKUIDelegate protocol but implements no
// -webView:requestMediaCapturePermissionForOrigin:initiatedByFrame:type:
// decisionHandler:, and WKWebView's documented default for a missing
// implementation is to deny. Chat dictation and Realtime therefore fail in the
// packaged app even though the operating system granted microphone access,
// because the denial happens inside the webview and never reaches AVFoundation.
//
// Wails exposes no option for this, so install the method on its class at
// startup. class_addMethod leaves an existing implementation untouched, so a
// future Wails release that ships its own handler keeps ownership.

static void ManifoldHandleMediaCapturePermission(id self, SEL _cmd,
                                                 WKWebView *webView,
                                                 WKSecurityOrigin *origin,
                                                 WKFrameInfo *frame,
                                                 NSInteger type,
                                                 void (^decisionHandler)(NSInteger)) {
  if (decisionHandler == nil) {
    return;
  }
  // WKMediaCaptureType: 0 camera, 1 microphone, 2 camera and microphone.
  // Manifold only ships microphone features, so anything requesting the camera
  // is denied rather than silently widened.
  if (type != 1) {
    decisionHandler(0); // WKPermissionDecisionDeny
    return;
  }
  if (@available(macOS 10.14, *)) {
    AVAuthorizationStatus status =
        [AVCaptureDevice authorizationStatusForMediaType:AVMediaTypeAudio];
    if (status != AVAuthorizationStatusAuthorized) {
      // The frontend preflights through ManifoldRequestMicrophoneAccess before
      // calling getUserMedia, so an unauthorized status here means the user
      // declined. Deny rather than prompting a second time.
      decisionHandler(0); // WKPermissionDecisionDeny
      return;
    }
  }
  decisionHandler(1); // WKPermissionDecisionGrant
}

// Returns 1 when the delegate method is present after this call, whether it was
// installed here or already provided by Wails.
int ManifoldInstallMediaCapturePermissionHandler(void) {
  @autoreleasepool {
    Class wailsContext = objc_getClass("WailsContext");
    if (wailsContext == nil) {
      return 0;
    }
    SEL selector = @selector(webView:
        requestMediaCapturePermissionForOrigin:initiatedByFrame:type:decisionHandler:);
    if ([wailsContext instancesRespondToSelector:selector]) {
      return 1;
    }
    // v@:@@@q@? - void return; self, _cmd, webView, origin, frame, then the
    // NSInteger capture type and the decision-handler block.
    BOOL added = class_addMethod(wailsContext, selector,
                                 (IMP)ManifoldHandleMediaCapturePermission,
                                 "v@:@@@q@?");
    return added ? 1 : 0;
  }
}
