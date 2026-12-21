//go:build darwin && cgo

#import <AppKit/AppKit.h>
#import <dispatch/dispatch.h>

@interface ManifoldOverlayView : NSView
@property (nonatomic, assign) BOOL hasPoint;
@property (nonatomic, assign) NSPoint point;
@property (nonatomic, strong) NSArray<NSValue *> *pathPoints;
@property (nonatomic, copy) NSString *labelText;
@property (nonatomic, assign) BOOL dryRun;
@end

@implementation ManifoldOverlayView

- (BOOL)isFlipped {
    return YES;
}

- (void)drawRect:(NSRect)dirtyRect {
    [[NSColor clearColor] set];
    NSRectFill(dirtyRect);

    NSColor *accent = self.dryRun
        ? [NSColor colorWithRed:0.96 green:0.62 blue:0.04 alpha:0.95]
        : [NSColor colorWithRed:0.06 green:0.72 blue:0.51 alpha:0.95];
    NSColor *fill = [accent colorWithAlphaComponent:0.18];

    NSPoint labelAnchor = NSZeroPoint;
    BOOL drawLabel = NO;

    if (self.pathPoints.count >= 2) {
        NSBezierPath *path = [NSBezierPath bezierPath];
        [path setLineWidth:3.0];
        [path setLineCapStyle:NSLineCapStyleRound];
        [path setLineJoinStyle:NSLineJoinStyleRound];
        NSPoint first = [self.pathPoints[0] pointValue];
        [path moveToPoint:first];
        for (NSUInteger i = 1; i < self.pathPoints.count; i++) {
            [path lineToPoint:[self.pathPoints[i] pointValue]];
        }
        [accent setStroke];
        [path stroke];

        // Start & end markers.
        NSPoint last = [self.pathPoints.lastObject pointValue];
        NSBezierPath *startDot = [NSBezierPath bezierPathWithOvalInRect:NSMakeRect(first.x - 5, first.y - 5, 10, 10)];
        [accent setFill];
        [startDot fill];

        NSBezierPath *endRing = [NSBezierPath bezierPathWithOvalInRect:NSMakeRect(last.x - 7, last.y - 7, 14, 14)];
        [endRing setLineWidth:2.5];
        [fill setFill];
        [endRing fill];
        [accent setStroke];
        [endRing stroke];

        labelAnchor = NSMakePoint(first.x + 12, first.y - 26);
        drawLabel = YES;
    } else if (self.hasPoint) {
        NSRect outer = NSMakeRect(self.point.x - 16, self.point.y - 16, 32, 32);
        NSBezierPath *ring = [NSBezierPath bezierPathWithOvalInRect:outer];
        [ring setLineWidth:3.0];
        [fill setFill];
        [ring fill];
        [accent setStroke];
        [ring stroke];

        NSRect inner = NSMakeRect(self.point.x - 4, self.point.y - 4, 8, 8);
        NSBezierPath *dot = [NSBezierPath bezierPathWithOvalInRect:inner];
        [accent setFill];
        [dot fill];

        labelAnchor = NSMakePoint(self.point.x + 20, self.point.y - 14);
        drawLabel = YES;
    }

    if (drawLabel && self.labelText.length > 0) {
        NSDictionary *attrs = @{
            NSFontAttributeName: [NSFont systemFontOfSize:12 weight:NSFontWeightSemibold],
            NSForegroundColorAttributeName: [NSColor whiteColor],
        };
        NSSize textSize = [self.labelText sizeWithAttributes:attrs];
        NSRect pill = NSMakeRect(labelAnchor.x, labelAnchor.y, textSize.width + 16, textSize.height + 8);
        if (pill.origin.x + pill.size.width > self.bounds.size.width - 8) {
            pill.origin.x = self.bounds.size.width - pill.size.width - 8;
        }
        if (pill.origin.y < 8) {
            pill.origin.y = 8;
        }
        NSBezierPath *bg = [NSBezierPath bezierPathWithRoundedRect:pill xRadius:6 yRadius:6];
        [[NSColor colorWithRed:0.06 green:0.09 blue:0.16 alpha:0.88] setFill];
        [bg fill];
        [accent setStroke];
        [bg setLineWidth:1.5];
        [bg stroke];
        [self.labelText drawAtPoint:NSMakePoint(pill.origin.x + 8, pill.origin.y + 4) withAttributes:attrs];
    }
}

@end

static NSWindow *gOverlayWindow = nil;
static ManifoldOverlayView *gOverlayView = nil;

static void ensureOverlayWindowOnMain(void) {
    NSScreen *screen = [NSScreen mainScreen];
    if (!screen) return;
    NSRect frame = screen.frame;
    if (!gOverlayWindow) {
        gOverlayWindow = [[NSWindow alloc]
            initWithContentRect:frame
                      styleMask:NSWindowStyleMaskBorderless
                        backing:NSBackingStoreBuffered
                          defer:NO];
        [gOverlayWindow setOpaque:NO];
        [gOverlayWindow setBackgroundColor:[NSColor clearColor]];
        [gOverlayWindow setIgnoresMouseEvents:YES];
        [gOverlayWindow setHasShadow:NO];
        [gOverlayWindow setLevel:NSFloatingWindowLevel];
        [gOverlayWindow setCollectionBehavior:
            NSWindowCollectionBehaviorCanJoinAllSpaces |
            NSWindowCollectionBehaviorFullScreenAuxiliary |
            NSWindowCollectionBehaviorTransient];
        gOverlayView = [[ManifoldOverlayView alloc] initWithFrame:NSMakeRect(0, 0, frame.size.width, frame.size.height)];
        [gOverlayWindow setContentView:gOverlayView];
    } else {
        [gOverlayWindow setFrame:frame display:NO];
        [gOverlayView setFrame:NSMakeRect(0, 0, frame.size.width, frame.size.height)];
    }
}

void manifoldOverlayShowPoint(double x, double y, const char *label, int dryRun) {
    NSString *text = label ? [NSString stringWithUTF8String:label] : @"";
    dispatch_async(dispatch_get_main_queue(), ^{
        @autoreleasepool {
            ensureOverlayWindowOnMain();
            if (!gOverlayWindow || !gOverlayView) return;
            gOverlayView.hasPoint = YES;
            gOverlayView.point = NSMakePoint(x, y);
            gOverlayView.pathPoints = nil;
            gOverlayView.labelText = text;
            gOverlayView.dryRun = dryRun != 0;
            [gOverlayView setNeedsDisplay:YES];
            [gOverlayWindow orderFrontRegardless];
        }
    });
}

void manifoldOverlayShowPath(const double *xs, const double *ys, int count, const char *label, int dryRun) {
    if (!xs || !ys || count < 2) return;
    NSMutableArray<NSValue *> *pts = [NSMutableArray arrayWithCapacity:(NSUInteger)count];
    for (int i = 0; i < count; i++) {
        [pts addObject:[NSValue valueWithPoint:NSMakePoint(xs[i], ys[i])]];
    }
    NSString *text = label ? [NSString stringWithUTF8String:label] : @"";
    dispatch_async(dispatch_get_main_queue(), ^{
        @autoreleasepool {
            ensureOverlayWindowOnMain();
            if (!gOverlayWindow || !gOverlayView) return;
            gOverlayView.hasPoint = NO;
            gOverlayView.pathPoints = pts;
            gOverlayView.labelText = text;
            gOverlayView.dryRun = dryRun != 0;
            [gOverlayView setNeedsDisplay:YES];
            [gOverlayWindow orderFrontRegardless];
        }
    });
}

void manifoldOverlayClear(void) {
    dispatch_async(dispatch_get_main_queue(), ^{
        @autoreleasepool {
            if (gOverlayWindow) {
                [gOverlayWindow orderOut:nil];
            }
        }
    });
}
