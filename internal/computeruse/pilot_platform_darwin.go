//go:build darwin && cgo

package computeruse

/*
#cgo LDFLAGS: -framework ApplicationServices -framework Carbon
#include <ApplicationServices/ApplicationServices.h>
#include <Carbon/Carbon.h>
#include <stdlib.h>
#cgo LDFLAGS: -framework AppKit
extern int manifoldFrontmostPID(void);
extern int manifoldWebHandler(const char *identifier);
extern int manifoldLaunchable(const char *identifier);
extern char *manifoldRunningBundle(const char *name);
extern char *manifoldAppName(void);
extern int manifoldOpenAccess(int screen);
extern int manifoldAlertWindows(uint32_t *ids, int max);
extern void manifoldSystemVersion(int *major, int *minor);
#include <dlfcn.h>
#include <stdatomic.h>
static _Atomic int stopped;
static OSStatus hot(EventHandlerCallRef ref,EventRef event,void *context){
 EventHotKeyID key;
 if(GetEventParameter(event,kEventParamDirectObject,typeEventHotKeyID,NULL,sizeof(key),NULL,&key)!=noErr || key.signature!=0x43554131)return eventNotHandledErr;
 atomic_store(&stopped,1);return noErr;
}
static int installStop(void){
 EventTypeSpec type={kEventClassKeyboard,kEventHotKeyPressed};
 EventHotKeyID key={0x43554131,1};EventHotKeyRef ref;
 return InstallApplicationEventHandler(hot,1,&type,NULL,NULL)==noErr && RegisterEventHotKey(kVK_Escape,cmdKey|optionKey|controlKey,key,GetApplicationEventTarget(),0,&ref)==noErr;
}
static int takeStop(void){return atomic_exchange(&stopped,0);}
static uint64_t inputs(int includeMotion){
 CGEventType types[]={kCGEventKeyDown,kCGEventLeftMouseDown,kCGEventRightMouseDown,kCGEventOtherMouseDown,kCGEventLeftMouseDragged,kCGEventRightMouseDragged,kCGEventOtherMouseDragged,kCGEventScrollWheel};
 uint64_t n=0;
 for(size_t i=0;i<sizeof(types)/sizeof(types[0]);i++)n+=CGEventSourceCounterForEventType(kCGEventSourceStateHIDSystemState,types[i]);
 if(includeMotion)n+=CGEventSourceCounterForEventType(kCGEventSourceStateHIDSystemState,kCGEventMouseMoved);
 return n;
}
static uint64_t seen(CGEventType type){return CGEventSourceCounterForEventType(kCGEventSourceStateHIDSystemState,type);}
static void requestAccessibility(void){
 const void *keys[]={kAXTrustedCheckOptionPrompt};const void *values[]={kCFBooleanTrue};
 CFDictionaryRef options=CFDictionaryCreate(NULL,keys,values,1,&kCFTypeDictionaryKeyCallBacks,&kCFTypeDictionaryValueCallBacks);
 AXIsProcessTrustedWithOptions(options);CFRelease(options);
}
// macOS 27.3 can allow control of single apps. Its option is looked up while
// running, so older systems and SDKs keep the question for all apps.
static int appTrusted(const char *bundle,int prompt){
 CFStringRef *target=(CFStringRef *)dlsym(RTLD_DEFAULT,"kAXTrustedCheckOptionTargetBundleIdentifier");
 CFMutableDictionaryRef options=CFDictionaryCreateMutable(NULL,0,&kCFTypeDictionaryKeyCallBacks,&kCFTypeDictionaryValueCallBacks);
 CFDictionarySetValue(options,kAXTrustedCheckOptionPrompt,prompt?kCFBooleanTrue:kCFBooleanFalse);
 CFStringRef identifier=CFStringCreateWithCString(NULL,bundle,kCFStringEncodingUTF8);
 if(target && *target && identifier)CFDictionarySetValue(options,*target,identifier);
 int ok=AXIsProcessTrustedWithOptions(options);
 if(identifier)CFRelease(identifier);
 CFRelease(options);
 return ok;
}
static int recentKeyboardInput(void) {
 return CGEventSourceSecondsSinceLastEventType(kCGEventSourceStateHIDSystemState, kCGEventKeyDown) < 2.0;
}
*/
import "C"
import "unsafe"

func launchableBundle(bundle string) bool {
	if !bundlePattern.MatchString(bundle) || deniedBundle(bundle) {
		return false
	}
	b := C.CString(bundle)
	defer C.free(unsafe.Pointer(b))
	return C.manifoldLaunchable(b) != 0
}

func runningBundle(name string) string {
	n := C.CString(name)
	defer C.free(unsafe.Pointer(n))
	b := C.manifoldRunningBundle(n)
	if b == nil {
		return ""
	}
	defer C.free(unsafe.Pointer(b))
	return C.GoString(b)
}

func HostAccess() (bool, bool) {
	return C.AXIsProcessTrusted() != 0, bool(C.CGPreflightScreenCaptureAccess())
}

// ReadAccess reports the permissions without asking for them.
func ReadAccess() Access {
	name := C.manifoldAppName()
	defer C.free(unsafe.Pointer(name))
	accessibility, screen := HostAccess()
	var major, minor C.int
	C.manifoldSystemVersion(&major, &minor)
	a := Access{Supported: true, Accessibility: accessibility, Screen: screen, App: C.GoString(name)}
	a.ControlPage, a.ScreenPage, a.PerApp = pageNames(int(major), int(minor))
	return a
}

func appTrusted(bundle string, prompt bool) bool {
	b := C.CString(bundle)
	defer C.free(unsafe.Pointer(b))
	ask := C.int(0)
	if prompt {
		ask = 1
	}
	return C.appTrusted(b, ask) != 0
}

func requestAccess(kind string) {
	if kind == AccessScreen {
		C.CGRequestScreenCaptureAccess()
		return
	}
	C.requestAccessibility()
}

func openAccess(kind string) bool {
	screen := C.int(0)
	if kind == AccessScreen {
		screen = 1
	}
	return C.manifoldOpenAccess(screen) != 0
}

// AlertWindows lists the system alerts on screen by window number. It reads no
// contents, needs no permission and cannot tell what an alert is about.
func AlertWindows() []uint32 {
	var ids [32]C.uint32_t
	n := int(C.manifoldAlertWindows(&ids[0], C.int(len(ids))))
	out := make([]uint32, 0, n)
	for _, id := range ids[:n] {
		out = append(out, uint32(id))
	}
	return out
}

func InstallStop() bool  { return C.installStop() != 0 }
func TakeStop() bool     { return C.takeStop() != 0 }
func InputCount() uint64 { return uint64(C.inputs(1)) }

// ReadInputCounts reads how much input the system has seen.
func ReadInputCounts() InputCounts {
	seen := func(types ...C.CGEventType) (n uint64) {
		for _, t := range types {
			n += uint64(C.seen(t))
		}
		return n
	}
	return InputCounts{
		Key:    seen(C.kCGEventKeyDown),
		Click:  seen(C.kCGEventLeftMouseDown, C.kCGEventRightMouseDown, C.kCGEventOtherMouseDown),
		Drag:   seen(C.kCGEventLeftMouseDragged, C.kCGEventRightMouseDragged, C.kCGEventOtherMouseDragged),
		Scroll: seen(C.kCGEventScrollWheel),
	}
}
func RecentKeyboardInput() bool { return C.recentKeyboardInput() != 0 }

func webHandler(bundle string) bool {
	b := C.CString(bundle)
	defer C.free(unsafe.Pointer(b))
	return C.manifoldWebHandler(b) != 0
}

func ForegroundPID() int { return int(C.manifoldFrontmostPID()) }
