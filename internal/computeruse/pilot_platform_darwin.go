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
func InstallStop() bool  { return C.installStop() != 0 }
func TakeStop() bool     { return C.takeStop() != 0 }
func InputCount() uint64 { return uint64(C.inputs(1)) }

// Pointer motion alone cannot enter text or activate a control. Direct chat
// checks physical input while the target app is frontmost.
func InteractiveInputCount() uint64 { return uint64(C.inputs(0)) }
func RecentKeyboardInput() bool     { return C.recentKeyboardInput() != 0 }

func webHandler(bundle string) bool {
	b := C.CString(bundle)
	defer C.free(unsafe.Pointer(b))
	return C.manifoldWebHandler(b) != 0
}

func ForegroundPID() int { return int(C.manifoldFrontmostPID()) }
