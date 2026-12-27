//go:build darwin && desktop && cgo

#import <Cocoa/Cocoa.h>
#import <WebKit/WebKit.h>

extern WKWebView *oslFindWebView(NSView *view);

void oslFocusWebView(void *window) {
    if (!window) return;
    NSWindow *win = (NSWindow *)window;
    [NSApp activateIgnoringOtherApps:YES];
    [win makeKeyAndOrderFront:nil];
    WKWebView *webView = oslFindWebView(win.contentView);
    if (webView != nil) {
        [win makeFirstResponder:webView];
    }
}
