#include "ax_darwin.h"

#include <ApplicationServices/ApplicationServices.h>
#include <string.h>
#include <unistd.h>

// Limits keep a broken or cyclic tree from hanging the driver. The caller's
// deadline covers everything else.
enum { MAX_ELEMENTS = 20000, MAX_DEPTH = 120 };
static const float MESSAGE_TIMEOUT = 5;

bool ax_trusted(void) { return AXIsProcessTrusted() && CGPreflightPostEventAccess(); }

static CFTypeRef copy_attribute(AXUIElementRef element, CFStringRef name) {
  CFTypeRef value = NULL;
  if (AXUIElementCopyAttributeValue(element, name, &value) != kAXErrorSuccess) return NULL;
  return value;
}

// copy_text returns a retained string attribute, or NULL if it is not a
// non-empty string.
static CFStringRef copy_text(AXUIElementRef element, CFStringRef name) {
  CFTypeRef value = copy_attribute(element, name);
  if (value && CFGetTypeID(value) == CFStringGetTypeID() && CFStringGetLength(value) > 0) return value;
  if (value) CFRelease(value);
  return NULL;
}

static CFStringRef copy_name(AXUIElementRef element) {
  CFStringRef name = copy_text(element, kAXTitleAttribute);
  if (!name) name = copy_text(element, kAXDescriptionAttribute);
  if (name) return name;
  CFTypeRef label = copy_attribute(element, kAXTitleUIElementAttribute);
  if (!label) return NULL;
  if (CFGetTypeID(label) == AXUIElementGetTypeID()) {
    name = copy_text(label, kAXValueAttribute);
    if (!name) name = copy_text(label, kAXTitleAttribute);
  }
  CFRelease(label);
  return name;
}

static const char *role_of(AXUIElementRef element) {
  static const struct { CFStringRef native; const char *role; } roles[] = {
      {CFSTR("AXWindow"), "window"},       {CFSTR("AXButton"), "button"},
      {CFSTR("AXTextField"), "textbox"},   {CFSTR("AXTextArea"), "textbox"},
      {CFSTR("AXPopUpButton"), "select"},  {CFSTR("AXCheckBox"), "checkbox"},
      {CFSTR("AXLink"), "link"},           {CFSTR("AXHeading"), "heading"},
      {CFSTR("AXStaticText"), "text"},
  };
  const char *found = "";
  CFStringRef native = copy_text(element, kAXRoleAttribute);
  if (!native) return found;
  for (size_t i = 0; i < sizeof roles / sizeof *roles; i++)
    if (CFEqual(native, roles[i].native)) found = roles[i].role;
  CFRelease(native);
  return found;
}

static bool enabled(AXUIElementRef element) {
  CFTypeRef value = copy_attribute(element, kAXEnabledAttribute);
  if (!value) return true;
  bool result = CFGetTypeID(value) != CFBooleanGetTypeID() || CFBooleanGetValue(value);
  CFRelease(value);
  return result;
}

// visit returns true to stop the walk.
typedef bool (*visitor)(AXUIElementRef element, void *context);

static bool walk(AXUIElementRef element, int depth, int *budget, visitor visit, void *context) {
  if (depth > MAX_DEPTH || --*budget < 0) return false;
  if (visit(element, context)) return true;
  CFTypeRef children = copy_attribute(element, kAXChildrenAttribute);
  if (!children) return false;
  bool stop = false;
  if (CFGetTypeID(children) == CFArrayGetTypeID())
    for (CFIndex i = 0; i < CFArrayGetCount(children) && !stop; i++)
      stop = walk(CFArrayGetValueAtIndex(children, i), depth + 1, budget, visit, context);
  CFRelease(children);
  return stop;
}

static void walk_windows(pid_t pid, visitor visit, void *context) {
  AXUIElementRef app = AXUIElementCreateApplication(pid);
  AXUIElementSetMessagingTimeout(app, MESSAGE_TIMEOUT);
  CFTypeRef windows = copy_attribute(app, kAXWindowsAttribute);
  if (windows) {
    int budget = MAX_ELEMENTS;
    if (CFGetTypeID(windows) == CFArrayGetTypeID())
      for (CFIndex i = 0; i < CFArrayGetCount(windows); i++)
        if (walk(CFArrayGetValueAtIndex(windows, i), 0, &budget, visit, context)) break;
    CFRelease(windows);
  }
  CFRelease(app);
}

static void append_field(CFMutableStringRef out, CFStringRef text) {
  if (text) CFStringAppend(out, text);
  CFStringAppend(out, CFSTR("\x1f"));
}

static bool dump_element(AXUIElementRef element, void *context) {
  const char *role = role_of(element);
  if (!*role) return false;
  CFMutableStringRef out = context;
  CFStringRef name = copy_name(element), value = copy_text(element, kAXValueAttribute);
  // A secure field reports bullets, but never record what one might hold.
  CFStringRef subrole = copy_text(element, kAXSubroleAttribute);
  if (value && subrole && CFEqual(subrole, kAXSecureTextFieldSubrole)) {
    CFRelease(value);
    value = NULL;
  }
  CFStringAppendCString(out, role, kCFStringEncodingUTF8);
  append_field(out, NULL);
  append_field(out, name);
  append_field(out, value);
  append_field(out, enabled(element) ? CFSTR("1") : CFSTR("0"));
  CFStringAppend(out, CFSTR("\x1e"));
  if (name) CFRelease(name);
  if (value) CFRelease(value);
  if (subrole) CFRelease(subrole);
  return false;
}

static char *copy_utf8(CFStringRef text) {
  CFIndex size = CFStringGetMaximumSizeForEncoding(CFStringGetLength(text), kCFStringEncodingUTF8) + 1;
  char *buffer = malloc(size);
  if (buffer && !CFStringGetCString(text, buffer, size, kCFStringEncodingUTF8)) {
    free(buffer);
    return NULL;
  }
  return buffer;
}

char *ax_dump(pid_t pid) {
  CFMutableStringRef out = CFStringCreateMutable(NULL, 0);
  walk_windows(pid, dump_element, out);
  char *result = CFStringGetLength(out) > 0 ? copy_utf8(out) : NULL;
  CFRelease(out);
  return result;
}

struct search {
  const char *role;
  CFStringRef name;
  AXUIElementRef found;
};

static bool match_element(AXUIElementRef element, void *context) {
  struct search *search = context;
  if (strcmp(role_of(element), search->role) != 0) return false;
  CFStringRef name = copy_name(element);
  // WebKit applies CSS text-transform to names, so case carries no meaning.
  bool match = name && CFStringCompare(name, search->name, kCFCompareCaseInsensitive) == kCFCompareEqualTo &&
               enabled(element);
  if (name) CFRelease(name);
  if (match) search->found = (AXUIElementRef)CFRetain(element);
  return match;
}

static AXUIElementRef copy_element(pid_t pid, const char *role, const char *name) {
  struct search search = {role, CFStringCreateWithCString(NULL, name, kCFStringEncodingUTF8), NULL};
  if (!search.name) return NULL;
  walk_windows(pid, match_element, &search);
  CFRelease(search.name);
  return search.found;
}

int ax_press(pid_t pid, const char *role, const char *name) {
  AXUIElementRef element = copy_element(pid, role, name);
  if (!element) return AX_NOT_FOUND;
  AXError err = AXUIElementPerformAction(element, kAXPressAction);
  CFRelease(element);
  return err == kAXErrorSuccess ? AX_OK : AX_FAILED;
}

void ax_raise(pid_t pid) {
  AXUIElementRef app = AXUIElementCreateApplication(pid);
  AXUIElementSetAttributeValue(app, kAXFrontmostAttribute, kCFBooleanTrue);
  CFRelease(app);
}

static bool post_key(pid_t pid, CGKeyCode key, CGEventFlags flags, const UniChar *text, size_t length) {
  for (int down = 1; down >= 0; down--) {
    CGEventRef event = CGEventCreateKeyboardEvent(NULL, key, down);
    if (!event) return false;
    CGEventSetFlags(event, flags);
    if (length) CGEventKeyboardSetUnicodeString(event, length, text);
    CGEventPostToPid(pid, event);
    CFRelease(event);
  }
  usleep(5000);
  return true;
}

int ax_write(pid_t pid, const char *role, const char *name, const char *text) {
  const CGKeyCode key_a = 0, key_delete = 51;
  AXUIElementRef element = copy_element(pid, role, name);
  if (!element) return AX_NOT_FOUND;
  // WebKit only routes keys to the active app's key window.
  ax_raise(pid);
  AXError err = AXUIElementSetAttributeValue(element, kAXFocusedAttribute, kCFBooleanTrue);
  CFRelease(element);
  CFStringRef string = CFStringCreateWithCString(NULL, text, kCFStringEncodingUTF8);
  bool ok = err == kAXErrorSuccess && string && post_key(pid, key_a, kCGEventFlagMaskCommand, NULL, 0) &&
            post_key(pid, key_delete, 0, NULL, 0);
  for (CFIndex i = 0; ok && i < CFStringGetLength(string); i++) {
    UniChar unit = CFStringGetCharacterAtIndex(string, i);
    ok = post_key(pid, 0, 0, &unit, 1);
  }
  if (string) CFRelease(string);
  return ok ? AX_OK : AX_FAILED;
}

struct menu_search {
  CFStringRef prefix;
  AXUIElementRef found;
};

static bool match_menu_item(AXUIElementRef element, void *context) {
  struct menu_search *search = context;
  CFStringRef role = copy_text(element, kAXRoleAttribute), title = copy_text(element, kAXTitleAttribute);
  bool match = role && title && CFEqual(role, kAXMenuItemRole) && CFStringHasPrefix(title, search->prefix);
  if (role) CFRelease(role);
  if (title) CFRelease(title);
  if (match) search->found = (AXUIElementRef)CFRetain(element);
  return match;
}

int ax_menu(pid_t pid, int index, const char *prefix) {
  int result = AX_NOT_FOUND;
  AXUIElementRef app = AXUIElementCreateApplication(pid);
  AXUIElementSetMessagingTimeout(app, MESSAGE_TIMEOUT);
  CFTypeRef bar = copy_attribute(app, kAXMenuBarAttribute);
  CFTypeRef menus = bar ? copy_attribute(bar, kAXChildrenAttribute) : NULL;
  struct menu_search search = {CFStringCreateWithCString(NULL, prefix, kCFStringEncodingUTF8), NULL};
  if (menus && search.prefix && CFArrayGetCount(menus) > index) {
    int budget = MAX_ELEMENTS;
    walk(CFArrayGetValueAtIndex(menus, index), 0, &budget, match_menu_item, &search);
  }
  if (search.found) {
    // Quit may end the app before it answers.
    AXError err = AXUIElementPerformAction(search.found, kAXPressAction);
    result = err == kAXErrorSuccess || err == kAXErrorCannotComplete ? AX_OK : AX_FAILED;
    CFRelease(search.found);
  }
  if (search.prefix) CFRelease(search.prefix);
  if (menus) CFRelease(menus);
  if (bar) CFRelease(bar);
  CFRelease(app);
  return result;
}

unsigned ax_window(pid_t pid) {
  CFArrayRef windows = CGWindowListCopyWindowInfo(
      kCGWindowListOptionOnScreenOnly | kCGWindowListExcludeDesktopElements, kCGNullWindowID);
  if (!windows) return 0;
  unsigned largest = 0;
  double area = 0;
  for (CFIndex i = 0; i < CFArrayGetCount(windows); i++) {
    CFDictionaryRef window = CFArrayGetValueAtIndex(windows, i);
    int owner = 0, id = 0;
    CGRect bounds = CGRectZero;
    CFNumberRef owner_ref = CFDictionaryGetValue(window, kCGWindowOwnerPID);
    CFNumberRef id_ref = CFDictionaryGetValue(window, kCGWindowNumber);
    CFDictionaryRef bounds_ref = CFDictionaryGetValue(window, kCGWindowBounds);
    if (owner_ref) CFNumberGetValue(owner_ref, kCFNumberIntType, &owner);
    if (id_ref) CFNumberGetValue(id_ref, kCFNumberIntType, &id);
    if (bounds_ref) CGRectMakeWithDictionaryRepresentation(bounds_ref, &bounds);
    if (owner == pid && bounds.size.width * bounds.size.height > area) {
      area = bounds.size.width * bounds.size.height;
      largest = (unsigned)id;
    }
  }
  CFRelease(windows);
  return largest;
}
