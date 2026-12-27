//go:build darwin && desktop && cgo

#import <Cocoa/Cocoa.h>
#include <stdint.h>

extern void oslStatusBarAction(uintptr_t handle, int action);
extern void oslStatusBarDestroyed(uintptr_t handle);

enum {
    kOSLStatusActionStart = 1,
    kOSLStatusActionContinue = 2,
    kOSLStatusActionStop = 3,
    kOSLStatusActionOpenTimer = 4,
    kOSLStatusActionOpenApp = 5,
    kOSLStatusActionQuit = 6,
};

static BOOL oslStatusParseHexColor(NSString *hex, CGFloat *r, CGFloat *g, CGFloat *b) {
    if (![hex isKindOfClass:NSString.class]) return NO;
    NSString *s = [hex hasPrefix:@"#"] ? [hex substringFromIndex:1] : hex;
    if (s.length != 6) return NO;
    unsigned int rgb = 0;
    NSScanner *scanner = [NSScanner scannerWithString:s];
    if (![scanner scanHexInt:&rgb] || !scanner.isAtEnd) return NO;
    *r = ((rgb >> 16) & 0xFF) / 255.0;
    *g = ((rgb >> 8) & 0xFF) / 255.0;
    *b = (rgb & 0xFF) / 255.0;
    return YES;
}

static NSImage *oslStatusSymbolImage(NSString *name, CGFloat pointSize, NSString *accessibilityDesc) {
    if (@available(macOS 11.0, *)) {
        NSImage *img = [NSImage imageWithSystemSymbolName:name accessibilityDescription:accessibilityDesc];
        if (!img) return nil;
        NSImageSymbolConfiguration *cfg = [NSImageSymbolConfiguration configurationWithPointSize:pointSize
                                                                                          weight:NSFontWeightRegular];
        NSImage *configured = [img imageWithSymbolConfiguration:cfg];
        NSImage *result = configured ?: img;
        [result setTemplate:YES];
        return result;
    }
    return nil;
}

static NSImage *oslStatusDotImage(NSString *hexColor) {
    CGFloat r = 34.0 / 255.0;
    CGFloat g = 197.0 / 255.0;
    CGFloat b = 94.0 / 255.0;
    oslStatusParseHexColor(hexColor, &r, &g, &b);

    NSColor *fill = [NSColor colorWithSRGBRed:r green:g blue:b alpha:1.0];
    NSColor *stroke = [NSColor colorWithSRGBRed:0.0 green:0.0 blue:0.0 alpha:0.22];

    NSImage *img = [NSImage imageWithSize:NSMakeSize(12.0, 14.0) flipped:NO drawingHandler:^BOOL(NSRect dstRect) {
        (void)dstRect;
        NSRect dotRect = NSMakeRect(2.0, 3.0, 8.0, 8.0);
        NSBezierPath *path = [NSBezierPath bezierPathWithOvalInRect:dotRect];
        [fill setFill];
        [path fill];
        [stroke setStroke];
        path.lineWidth = 0.5;
        [path stroke];
        return YES;
    }];
    [img setTemplate:NO];
    return img;
}

static const CGFloat kOSLStatusMinWidth = 160.0;
static const CGFloat kOSLStatusHorizontalPadding = 16.0;

static NSFont *oslStatusMenuBarFont(void) {
    CGFloat size = [NSFont menuBarFontOfSize:0].pointSize;
    if (size <= 0.0) size = 13.0;
    return [NSFont monospacedDigitSystemFontOfSize:size weight:NSFontWeightRegular];
}

static NSAttributedString *oslStatusAttributedTitle(NSString *title) {
    NSDictionary *attrs = @{ NSFontAttributeName: oslStatusMenuBarFont() };
    return [[[NSAttributedString alloc] initWithString:(title ?: @"") attributes:attrs] autorelease];
}

@interface OSLStatusBarController : NSObject
@property(nonatomic, assign) uintptr_t callbackHandle;
@property(nonatomic, assign) BOOL destroyed;
@property(nonatomic, retain) NSStatusItem *statusItem;
@property(nonatomic, retain) NSMenu *menu;
@property(nonatomic, retain) NSMenuItem *statusRow;
@property(nonatomic, retain) NSMenuItem *detailRow;
@property(nonatomic, retain) NSMenuItem *todayRow;
@property(nonatomic, retain) NSMenuItem *stopItem;
@property(nonatomic, retain) NSMenuItem *editItem;
@property(nonatomic, retain) NSMenuItem *startItem;
@property(nonatomic, retain) NSMenuItem *continueItem;
@property(nonatomic, retain) NSMenuItem *openTrackerItem;
@property(nonatomic, retain) NSImage *idleImage;
@property(nonatomic, retain) NSImage *cachedDotImage;
@property(nonatomic, copy) NSString *cachedDotHex;
@end

@implementation OSLStatusBarController

- (instancetype)initWithHandle:(uintptr_t)handle {
    self = [super init];
    if (!self) return nil;

    _callbackHandle = handle;
    _idleImage = [oslStatusSymbolImage(@"timer", 14.0, @"Open Source Life Stopwatch") retain];

    _statusItem = [[[NSStatusBar systemStatusBar] statusItemWithLength:NSVariableStatusItemLength] retain];
    _menu = [[NSMenu alloc] initWithTitle:@"Open Source Life"];
    _menu.autoenablesItems = NO;

    _statusRow = [[NSMenuItem alloc] initWithTitle:@"Stopwatch · Idle" action:nil keyEquivalent:@""];
    _statusRow.enabled = NO;
    [_menu addItem:_statusRow];

    _detailRow = [[NSMenuItem alloc] initWithTitle:@"" action:nil keyEquivalent:@""];
    _detailRow.enabled = NO;
    _detailRow.hidden = YES;
    [_menu addItem:_detailRow];

    _todayRow = [[NSMenuItem alloc] initWithTitle:@"" action:nil keyEquivalent:@""];
    _todayRow.enabled = NO;
    _todayRow.hidden = YES;
    [_menu addItem:_todayRow];

    [_menu addItem:[NSMenuItem separatorItem]];

    _stopItem = [self makeActionItem:@"Stop Timer" tag:kOSLStatusActionStop symbol:@"stop.fill"];
    _stopItem.hidden = YES;
    [_menu addItem:_stopItem];

    _editItem = [self makeActionItem:@"Edit Timer…" tag:kOSLStatusActionOpenTimer symbol:@"pencil"];
    _editItem.hidden = YES;
    [_menu addItem:_editItem];

    _startItem = [self makeActionItem:@"Start Stopwatch" tag:kOSLStatusActionStart symbol:@"play.fill"];
    [_menu addItem:_startItem];

    _continueItem = [self makeActionItem:@"Continue Last" tag:kOSLStatusActionContinue symbol:@"arrow.clockwise"];
    _continueItem.hidden = YES;
    [_menu addItem:_continueItem];

    _openTrackerItem = [self makeActionItem:@"Open Time Tracker" tag:kOSLStatusActionOpenTimer symbol:@"clock"];
    [_menu addItem:_openTrackerItem];

    [_menu addItem:[NSMenuItem separatorItem]];

    NSMenuItem *openAppItem = [self makeActionItem:@"Open OSL" tag:kOSLStatusActionOpenApp symbol:nil];
    [_menu addItem:openAppItem];
    [openAppItem release];

    NSMenuItem *quitItem = [self makeActionItem:@"Quit OSL" tag:kOSLStatusActionQuit symbol:nil];
    [_menu addItem:quitItem];
    [quitItem release];

    _statusItem.menu = _menu;
    NSStatusBarButton *button = _statusItem.button;
    if (button) {
        button.imageHugsTitle = YES;
        button.attributedTitle = oslStatusAttributedTitle(@"No timer running");
        button.image = _idleImage;
        button.imagePosition = NSImageLeft;
        button.toolTip = @"Stopwatch idle";
        [self updateStatusItemLength];
    }
    return self;
}

- (NSMenuItem *)makeActionItem:(NSString *)title tag:(NSInteger)tag symbol:(NSString *)symbolName {
    NSMenuItem *item = [[NSMenuItem alloc] initWithTitle:title action:@selector(handleMenuItem:) keyEquivalent:@""];
    item.target = self;
    item.tag = tag;
    item.enabled = YES;
    if (symbolName.length > 0) {
        item.image = oslStatusSymbolImage(symbolName, 13.0, nil);
    }
    return item;
}

- (void)handleMenuItem:(id)sender {
    if (self.destroyed) return;
    if (![sender isKindOfClass:NSMenuItem.class]) return;
    NSMenuItem *item = (NSMenuItem *)sender;
    if (self.callbackHandle != 0) {
        oslStatusBarAction(self.callbackHandle, (int)item.tag);
    }
}

- (NSImage *)dotImageForHex:(NSString *)hex {
    NSString *key = hex.length > 0 ? hex : @"#22c55e";
    if (self.cachedDotImage && [self.cachedDotHex isEqualToString:key]) {
        return self.cachedDotImage;
    }
    NSImage *img = oslStatusDotImage(key);
    self.cachedDotImage = img;
    self.cachedDotHex = key;
    return img;
}

- (void)updateStatusItemLength {
    NSStatusBarButton *button = self.statusItem.button;
    if (!button) return;
    CGFloat naturalWidth = button.fittingSize.width + kOSLStatusHorizontalPadding;
    if (naturalWidth < kOSLStatusMinWidth) {
        self.statusItem.length = kOSLStatusMinWidth;
    } else {
        self.statusItem.length = NSVariableStatusItemLength;
    }
}

- (void)applyRunning:(BOOL)running
             canEdit:(BOOL)canEdit
         buttonTitle:(NSString *)buttonTitle
             tooltip:(NSString *)tooltip
              dotHex:(NSString *)dotHex
          statusText:(NSString *)statusText
          detailText:(NSString *)detailText
           todayText:(NSString *)todayText
       continueTitle:(NSString *)continueTitle {
    if (self.destroyed || !self.statusItem) return;

    NSStatusBarButton *button = self.statusItem.button;
    if (button) {
        button.imageHugsTitle = YES;
        if (running) {
            NSString *title = buttonTitle.length > 0 ? buttonTitle : @"0:00:00 · Untitled timer";
            button.attributedTitle = oslStatusAttributedTitle(title);
            button.image = [self dotImageForHex:dotHex];
            button.imagePosition = NSImageLeft;
        } else {
            NSString *title = buttonTitle.length > 0 ? buttonTitle : @"No timer running";
            button.attributedTitle = oslStatusAttributedTitle(title);
            button.image = self.idleImage;
            button.imagePosition = NSImageLeft;
        }
        button.toolTip = tooltip.length > 0 ? tooltip : @"Open Source Life";
        [self updateStatusItemLength];
    }

    self.statusRow.title = statusText.length > 0 ? statusText : (running ? @"Running" : @"Stopwatch · Idle");

    if (detailText.length > 0) {
        self.detailRow.title = detailText;
        self.detailRow.hidden = NO;
    } else {
        self.detailRow.hidden = YES;
    }

    if (todayText.length > 0) {
        self.todayRow.title = todayText;
        self.todayRow.hidden = NO;
    } else {
        self.todayRow.hidden = YES;
    }

    self.stopItem.hidden = !(running && canEdit);
    self.editItem.hidden = !running;
    self.startItem.hidden = running || !canEdit;

    if (!running && canEdit && continueTitle.length > 0) {
        self.continueItem.title = continueTitle;
        self.continueItem.hidden = NO;
    } else {
        self.continueItem.hidden = YES;
    }

    self.openTrackerItem.hidden = running;
}

- (void)teardown {
    self.destroyed = YES;
    uintptr_t h = self.callbackHandle;
    self.callbackHandle = 0;
    if (self.statusItem) {
        self.statusItem.menu = nil;
        [[NSStatusBar systemStatusBar] removeStatusItem:self.statusItem];
        self.statusItem = nil;
    }
    if (h != 0) {
        oslStatusBarDestroyed(h);
    }
}

- (void)dealloc {
    [_statusItem release];
    [_menu release];
    [_statusRow release];
    [_detailRow release];
    [_todayRow release];
    [_stopItem release];
    [_editItem release];
    [_startItem release];
    [_continueItem release];
    [_openTrackerItem release];
    [_idleImage release];
    [_cachedDotImage release];
    [_cachedDotHex release];
    [super dealloc];
}

@end

static NSString *oslNSStringOrEmpty(const char *s) {
    if (!s || s[0] == '\0') return @"";
    NSString *str = [NSString stringWithUTF8String:s];
    return str ?: @"";
}

void *oslCreateStatusBar(uintptr_t handle) {
    OSLStatusBarController *ctrl = [[OSLStatusBarController alloc] initWithHandle:handle];
    return (void *)ctrl;
}

void oslUpdateStatusBar(
    void *ctrlPtr,
    int running,
    int canEdit,
    const char *buttonTitle,
    const char *tooltip,
    const char *dotHex,
    const char *statusText,
    const char *detailText,
    const char *todayText,
    const char *continueTitle
) {
    if (!ctrlPtr) return;
    OSLStatusBarController *ctrl = (OSLStatusBarController *)ctrlPtr;
    NSString *nsButtonTitle = oslNSStringOrEmpty(buttonTitle);
    NSString *nsTooltip = oslNSStringOrEmpty(tooltip);
    NSString *nsDotHex = oslNSStringOrEmpty(dotHex);
    NSString *nsStatusText = oslNSStringOrEmpty(statusText);
    NSString *nsDetailText = oslNSStringOrEmpty(detailText);
    NSString *nsTodayText = oslNSStringOrEmpty(todayText);
    NSString *nsContinueTitle = oslNSStringOrEmpty(continueTitle);

    void (^apply)(void) = ^{
        [ctrl applyRunning:(running != 0)
                   canEdit:(canEdit != 0)
               buttonTitle:nsButtonTitle
                   tooltip:nsTooltip
                    dotHex:nsDotHex
                statusText:nsStatusText
                detailText:nsDetailText
                 todayText:nsTodayText
             continueTitle:nsContinueTitle];
    };
    if ([NSThread isMainThread]) {
        apply();
    } else {
        dispatch_async(dispatch_get_main_queue(), apply);
    }
}

void oslDestroyStatusBar(void *ctrlPtr) {
    if (!ctrlPtr) return;
    OSLStatusBarController *ctrl = (OSLStatusBarController *)ctrlPtr;
    void (^cleanup)(void) = ^{
        [ctrl teardown];
        [ctrl release];
    };
    if ([NSThread isMainThread]) {
        cleanup();
    } else {
        dispatch_async(dispatch_get_main_queue(), cleanup);
    }
}
