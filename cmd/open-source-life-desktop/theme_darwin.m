//go:build darwin && desktop && cgo

#import <Cocoa/Cocoa.h>
#import <WebKit/WebKit.h>
#import <objc/runtime.h>

extern WKWebView *oslFindWebView(NSView *view);

static NSString *const kOSLThemeModeKey = @"oslThemeMode";
static NSString *const kOSLThemeMessageName = @"oslTheme";

static BOOL oslThemeSameOriginParts(NSString *scheme, NSString *host, NSInteger port, NSURL *expected) {
    return expected != nil &&
        [scheme isEqualToString:expected.scheme] &&
        [host isEqualToString:expected.host] &&
        port == expected.port.integerValue;
}

static NSString *oslNormalizeThemeMode(id value) {
    if ([value isKindOfClass:NSString.class]) {
        NSString *s = (NSString *)value;
        if ([s isEqualToString:@"dark"] || [s isEqualToString:@"light"] || [s isEqualToString:@"system"]) {
            return s;
        }
    }
    return @"system";
}

static NSString *oslSavedThemeModeString(void) {
    id raw = [[NSUserDefaults standardUserDefaults] objectForKey:kOSLThemeModeKey];
    return oslNormalizeThemeMode(raw);
}

static BOOL oslAppearanceIsDark(NSAppearance *appearance) {
    if (!appearance) return NO;
    NSAppearanceName match = [appearance bestMatchFromAppearancesWithNames:@[
        NSAppearanceNameAqua,
        NSAppearanceNameDarkAqua,
    ]];
    return [match isEqualToString:NSAppearanceNameDarkAqua];
}

static BOOL oslSystemIsDark(void) {
    if (NSApp != nil) {
        NSAppearance *effective = NSApp.effectiveAppearance;
        if (effective != nil) {
            return oslAppearanceIsDark(effective);
        }
    }
    NSString *style = [[NSUserDefaults standardUserDefaults] stringForKey:@"AppleInterfaceStyle"];
    return style != nil && [style caseInsensitiveCompare:@"Dark"] == NSOrderedSame;
}

static BOOL oslParseHexColor(NSString *hex, int *r, int *g, int *b) {
    if (![hex isKindOfClass:NSString.class]) return NO;
    NSString *s = [hex hasPrefix:@"#"] ? [hex substringFromIndex:1] : hex;
    if (s.length != 6) return NO;
    unsigned int rgb = 0;
    NSScanner *scanner = [NSScanner scannerWithString:s];
    if (![scanner scanHexInt:&rgb] || !scanner.isAtEnd) return NO;
    *r = (int)((rgb >> 16) & 0xFF);
    *g = (int)((rgb >> 8) & 0xFF);
    *b = (int)(rgb & 0xFF);
    return YES;
}

static void oslApplyThemeToWindow(NSWindow *win, NSString *rawMode, NSString *canvasHex) {
    if (!win) return;
    NSString *mode = oslNormalizeThemeMode(rawMode);

    if ([mode isEqualToString:@"dark"]) {
        win.appearance = [NSAppearance appearanceNamed:NSAppearanceNameDarkAqua];
    } else if ([mode isEqualToString:@"light"]) {
        win.appearance = [NSAppearance appearanceNamed:NSAppearanceNameAqua];
    } else {
        win.appearance = nil;
    }

    BOOL isDark = NO;
    if ([mode isEqualToString:@"dark"]) {
        isDark = YES;
    } else if ([mode isEqualToString:@"light"]) {
        isDark = NO;
    } else if (win.effectiveAppearance != nil) {
        isDark = oslAppearanceIsDark(win.effectiveAppearance);
    } else {
        isDark = oslSystemIsDark();
    }

    int r = isDark ? 13 : 250;
    int g = isDark ? 14 : 248;
    int b = isDark ? 19 : 255;
    oslParseHexColor(canvasHex, &r, &g, &b);

    NSColor *bg = [NSColor colorWithSRGBRed:r / 255.0 green:g / 255.0 blue:b / 255.0 alpha:1.0];
    [win setOpaque:YES];
    [win setBackgroundColor:bg];

    NSView *contentView = win.contentView;
    if (contentView) {
        contentView.wantsLayer = YES;
        contentView.layer.backgroundColor = bg.CGColor;
    }

    WKWebView *webView = oslFindWebView(contentView);
    if (webView) {
        for (NSView *v = webView.superview; v && v != contentView; v = v.superview) {
            v.wantsLayer = YES;
            v.layer.backgroundColor = bg.CGColor;
        }
        if (@available(macOS 12.0, *)) {
            webView.underPageBackgroundColor = bg;
        }
        if (webView.layer) {
            webView.layer.backgroundColor = bg.CGColor;
        }
    }
}

@interface OSLThemeMessageHandler : NSObject <WKScriptMessageHandler>
@property(nonatomic, copy) NSURL *origin;
@end

@implementation OSLThemeMessageHandler
- (void)dealloc {
    [_origin release];
    [super dealloc];
}

- (void)userContentController:(WKUserContentController *)userContentController
      didReceiveScriptMessage:(WKScriptMessage *)message {
    (void)userContentController;
    WKFrameInfo *frame = message.frameInfo;
    WKSecurityOrigin *secOrigin = frame.securityOrigin;
    NSURL *pageURL = message.webView.URL;
    BOOL trusted = frame.isMainFrame &&
        oslThemeSameOriginParts(secOrigin.protocol, secOrigin.host, secOrigin.port, self.origin) &&
        oslThemeSameOriginParts(pageURL.scheme, pageURL.host, pageURL.port.integerValue, self.origin);
    if (!trusted) return;
    if (![message.body isKindOfClass:NSDictionary.class]) return;

    NSDictionary *payload = (NSDictionary *)message.body;
    NSString *mode = oslNormalizeThemeMode(payload[@"mode"]);
    NSString *canvas = [payload[@"canvas"] isKindOfClass:NSString.class] ? payload[@"canvas"] : nil;

    [[NSUserDefaults standardUserDefaults] setObject:mode forKey:kOSLThemeModeKey];
    oslApplyThemeToWindow(message.webView.window, mode, canvas);
}
@end

int oslInitialThemeMode(void) {
    NSString *mode = oslSavedThemeModeString();
    if ([mode isEqualToString:@"light"]) return 1;
    if ([mode isEqualToString:@"dark"]) return 2;
    return 0;
}

int oslInitialThemeIsDark(void) {
    NSString *mode = oslSavedThemeModeString();
    if ([mode isEqualToString:@"dark"]) return 1;
    if ([mode isEqualToString:@"light"]) return 0;
    return oslSystemIsDark() ? 1 : 0;
}

void oslInstallThemeBridge(void *window, const char *origin) {
    if (!window || !origin) return;
    NSWindow *win = (NSWindow *)window;
    oslApplyThemeToWindow(win, oslSavedThemeModeString(), nil);

    WKWebView *webView = oslFindWebView(win.contentView);
    if (!webView) return;

    static char themeHandlerKey;
    OSLThemeMessageHandler *handler = objc_getAssociatedObject(webView, &themeHandlerKey);
    if (!handler) {
        handler = [[OSLThemeMessageHandler alloc] init];
        [webView.configuration.userContentController addScriptMessageHandler:handler name:kOSLThemeMessageName];
        objc_setAssociatedObject(webView, &themeHandlerKey, handler, OBJC_ASSOCIATION_RETAIN_NONATOMIC);
        [handler release];
    }
    handler.origin = [NSURL URLWithString:[NSString stringWithUTF8String:origin]];
}

void oslRefreshSystemTheme(void *window) {
    if (!window) return;
    oslApplyThemeToWindow((NSWindow *)window, oslSavedThemeModeString(), nil);
}
