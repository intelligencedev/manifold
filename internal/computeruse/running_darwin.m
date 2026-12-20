//go:build darwin && cgo

#import <AppKit/AppKit.h>
#include <string.h>

// Resolve one regular running app, or one installed application in the
// standard application directories. The driver independently
// verifies the resulting bundle and process before the first observation.
static BOOL regularApp(NSURL *url) {
    if (!url.isFileURL || ![url.pathExtension isEqual:@"app"]) return NO;
    NSBundle *bundle = [NSBundle bundleWithURL:url];
    return bundle.bundleIdentifier.length && [bundle.infoDictionary[@"CFBundlePackageType"] isEqual:@"APPL"]
        && ![bundle.infoDictionary[@"LSUIElement"] boolValue]
        && ![bundle.infoDictionary[@"LSBackgroundOnly"] boolValue];
}

static BOOL installed(NSURL *url) {
    // System app aliases in /Applications can resolve onto the sealed App
    // cryptex. Check the canonical parent, including for Launch Services URLs.
    NSURL *resolved = url.URLByResolvingSymlinksInPath;
    NSString *dir = resolved.URLByDeletingLastPathComponent.path;
    return [@[@"/Applications", @"/System/Applications", @"/Applications/Utilities",
              @"/System/Applications/Utilities", @"/System/Cryptexes/App/System/Applications",
              @"/System/Volumes/Preboot/Cryptexes/App/System/Applications"] containsObject:dir] &&
           regularApp(resolved);
}

int manifoldLaunchable(const char *identifier) {
    @autoreleasepool {
        NSString *bid = [NSString stringWithUTF8String:identifier];
        NSURL *url = [NSWorkspace.sharedWorkspace URLForApplicationWithBundleIdentifier:bid];
        return url && installed(url) && [[NSBundle bundleWithURL:url.URLByResolvingSymlinksInPath].bundleIdentifier isEqual:bid];
    }
}

char *manifoldRunningBundle(const char *name) {
    @autoreleasepool {
        NSString *query = [NSString stringWithUTF8String:name];
        NSString *found = nil;
        for (NSRunningApplication *app in NSWorkspace.sharedWorkspace.runningApplications) {
            if (app.activationPolicy != NSApplicationActivationPolicyRegular || app.terminated) continue;
            if (!app.localizedName || !app.bundleIdentifier ||
                [app.localizedName caseInsensitiveCompare:query] != NSOrderedSame) continue;
            if (found) return NULL;
            found = app.bundleIdentifier;
        }
        if (found) return strdup(found.UTF8String);
        NSFileManager *fm = NSFileManager.defaultManager;
        for (NSString *dir in @[@"/System/Applications", @"/Applications",
                                @"/System/Applications/Utilities", @"/Applications/Utilities"]) {
            NSURL *root = [NSURL fileURLWithPath:dir isDirectory:YES];
            for (NSURL *url in [fm contentsOfDirectoryAtURL:root includingPropertiesForKeys:nil
                                                  options:NSDirectoryEnumerationSkipsHiddenFiles error:NULL]) {
                if ([url.lastPathComponent.stringByDeletingPathExtension caseInsensitiveCompare:query] != NSOrderedSame ||
                    !installed(url)) continue;
                NSString *bid = [NSBundle bundleWithURL:url.URLByResolvingSymlinksInPath].bundleIdentifier;
                if (found && ![found isEqual:bid]) return NULL;
                found = bid;
            }
        }
        return found ? strdup(found.UTF8String) : NULL;
    }
}

// Capability, not an application allowlist. Never launch a URL while resolving it.
int manifoldWebHandler(const char *identifier) {
    @autoreleasepool {
        NSString *bid = [NSString stringWithUTF8String:identifier];
        NSURL *app = [NSWorkspace.sharedWorkspace URLForApplicationWithBundleIdentifier:bid];
        if (!app || !installed(app)) return 0;
        NSBundle *bundle = [NSBundle bundleWithURL:app.URLByResolvingSymlinksInPath];
        if (![bundle.bundleIdentifier isEqual:bid]) return 0;
        NSMutableSet *schemes = [NSMutableSet set];
        for (NSDictionary *entry in bundle.infoDictionary[@"CFBundleURLTypes"]) {
            for (NSString *scheme in entry[@"CFBundleURLSchemes"])
                if ([scheme isKindOfClass:NSString.class]) [schemes addObject:scheme.lowercaseString];
        }
        return [schemes containsObject:@"https"] && [schemes containsObject:@"http"];
    }
}

int manifoldFrontmostPID(void) {
    @autoreleasepool { return NSWorkspace.sharedWorkspace.frontmostApplication.processIdentifier; }
}

