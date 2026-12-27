#import "../media_permissions_darwin.m"
#import "../theme_darwin.m"
#include <assert.h>
#include <math.h>

static BOOL colorMatchesRGB(NSColor *color, int r, int g, int b) {
    NSColor *srgb = [color colorUsingColorSpace:NSColorSpace.sRGBColorSpace];
    if (!srgb) return NO;
    return fabs(srgb.redComponent * 255.0 - r) < 1.0 &&
        fabs(srgb.greenComponent * 255.0 - g) < 1.0 &&
        fabs(srgb.blueComponent * 255.0 - b) < 1.0 &&
        fabs(srgb.alphaComponent - 1.0) < 0.01;
}

int main(void) {
    @autoreleasepool {
        [NSApplication sharedApplication];

        int r = 0, g = 0, b = 0;
        assert(oslParseHexColor(@"#0d1117", &r, &g, &b));
        assert(r == 13 && g == 17 && b == 23);
        assert(oslParseHexColor(@"ffffff", &r, &g, &b));
        assert(r == 255 && g == 255 && b == 255);
        assert(!oslParseHexColor(@"#fff", &r, &g, &b));
        assert(!oslParseHexColor(@"invalid", &r, &g, &b));

        assert([oslNormalizeThemeMode(@"dark") isEqualToString:@"dark"]);
        assert([oslNormalizeThemeMode(@"light") isEqualToString:@"light"]);
        assert([oslNormalizeThemeMode(@"system") isEqualToString:@"system"]);
        assert([oslNormalizeThemeMode(@"bogus") isEqualToString:@"system"]);

        NSURL *origin = [NSURL URLWithString:@"http://127.0.0.1:44122"];
        assert(oslThemeSameOriginParts(@"http", @"127.0.0.1", 44122, origin));
        assert(!oslThemeSameOriginParts(@"http", @"127.0.0.1", 44123, origin));
        assert(!oslThemeSameOriginParts(@"https", @"127.0.0.1", 44122, origin));

        NSWindow *win = [[NSWindow alloc] initWithContentRect:NSMakeRect(0, 0, 400, 300)
                                                    styleMask:NSWindowStyleMaskTitled | NSWindowStyleMaskResizable
                                                      backing:NSBackingStoreBuffered
                                                        defer:NO];
        WKWebViewConfiguration *cfg = [[WKWebViewConfiguration alloc] init];
        WKWebView *webView = [[WKWebView alloc] initWithFrame:win.contentView.bounds configuration:cfg];
        [win.contentView addSubview:webView];

        oslApplyThemeToWindow(win, @"dark", @"#0d1117");
        assert(win.isOpaque);
        assert([win.appearance.name isEqualToString:NSAppearanceNameDarkAqua]);
        assert(colorMatchesRGB(win.backgroundColor, 13, 17, 23));
        assert(win.contentView.wantsLayer);
        assert(win.contentView.layer.backgroundColor != NULL);
        if (@available(macOS 12.0, *)) {
            assert(colorMatchesRGB(webView.underPageBackgroundColor, 13, 17, 23));
        }

        oslApplyThemeToWindow(win, @"light", @"#ffffff");
        assert(win.isOpaque);
        assert([win.appearance.name isEqualToString:NSAppearanceNameAqua]);
        assert(colorMatchesRGB(win.backgroundColor, 255, 255, 255));
        if (@available(macOS 12.0, *)) {
            assert(colorMatchesRGB(webView.underPageBackgroundColor, 255, 255, 255));
        }

        oslApplyThemeToWindow(win, @"system", nil);
        assert(win.appearance == nil);

        // Installing the bridge multiple times must be idempotent and never throw.
        oslInstallThemeBridge((void *)win, "http://127.0.0.1:44122");
        oslInstallThemeBridge((void *)win, "http://127.0.0.1:44122");

        [webView release];
        [cfg release];
        [win release];
        puts("Native theme sync: NSWindow, backing layers, appearance, underPageBackgroundColor, and idempotent bridge passed.");
    }
    return 0;
}
