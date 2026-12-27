//go:build darwin && desktop && cgo

#import <Cocoa/Cocoa.h>
#import <WebKit/WebKit.h>
#import <objc/runtime.h>

// Forward every other delegate callback to Wails; only customize media prompts
// and target="_blank" / new-window link handling.
@interface OSLMediaPermissionDelegate : NSObject <WKUIDelegate>
@property(nonatomic, retain) id<WKUIDelegate> original;
@property(nonatomic, copy) NSURL *origin;
@property(nonatomic, copy) BOOL (^openURLHandler)(NSURL *url);
@end

static BOOL sameOrigin(NSString *scheme, NSString *host, NSInteger port, NSURL *expected) {
    return [scheme isEqualToString:expected.scheme] &&
        [host isEqualToString:expected.host] && port == expected.port.integerValue;
}

static BOOL oslCanOpenExternally(NSURL *url) {
    if (!url) return NO;
    NSString *scheme = url.scheme.lowercaseString;
    if ([scheme isEqualToString:@"http"] || [scheme isEqualToString:@"https"]) {
        return url.host.length > 0;
    }
    return [scheme isEqualToString:@"mailto"] || [scheme isEqualToString:@"tel"] ||
        [scheme isEqualToString:@"obsidian"];
}

@implementation OSLMediaPermissionDelegate
- (BOOL)respondsToSelector:(SEL)selector {
    return [super respondsToSelector:selector] || [self.original respondsToSelector:selector];
}
- (id)forwardingTargetForSelector:(SEL)selector { return self.original; }
- (void)dealloc { [_original release]; [_origin release]; [_openURLHandler release]; [super dealloc]; }

- (WKWebView *)webView:(WKWebView *)webView
    createWebViewWithConfiguration:(WKWebViewConfiguration *)configuration
               forNavigationAction:(WKNavigationAction *)navigationAction
                    windowFeatures:(WKWindowFeatures *)windowFeatures {
    NSURL *url = navigationAction.request.URL;
    if (oslCanOpenExternally(url)) {
        if (self.openURLHandler) {
            self.openURLHandler(url);
        } else {
            [[NSWorkspace sharedWorkspace] openURL:url];
        }
        return nil;
    }
    if ([self.original respondsToSelector:_cmd]) {
        return [self.original webView:webView
            createWebViewWithConfiguration:configuration
                       forNavigationAction:navigationAction
                            windowFeatures:windowFeatures];
    }
    return nil;
}

- (void)webView:(WKWebView *)webView
    requestMediaCapturePermissionForOrigin:(WKSecurityOrigin *)origin
                         initiatedByFrame:(WKFrameInfo *)frame
                                     type:(WKMediaCaptureType)type
                          decisionHandler:(void (^)(WKPermissionDecision))decisionHandler {
    BOOL trusted = frame.isMainFrame &&
        sameOrigin(origin.protocol, origin.host, origin.port, self.origin) &&
        sameOrigin(webView.URL.scheme, webView.URL.host, webView.URL.port.integerValue, self.origin);
    if (!trusted) {
        // Never label another website or an embedded frame as this application.
        if ([self.original respondsToSelector:_cmd]) {
            [self.original webView:webView requestMediaCapturePermissionForOrigin:origin
                initiatedByFrame:frame type:type decisionHandler:decisionHandler];
        } else {
            decisionHandler(WKPermissionDecisionPrompt);
        }
        return;
    }
    if (!webView.window) { decisionHandler(WKPermissionDecisionDeny); return; }
    NSString *devices;
    switch (type) {
        case WKMediaCaptureTypeCamera: devices = @"camera"; break;
        case WKMediaCaptureTypeMicrophone: devices = @"microphone"; break;
        case WKMediaCaptureTypeCameraAndMicrophone: devices = @"camera and microphone"; break;
        default: decisionHandler(WKPermissionDecisionDeny); return;
    }
    NSBundle *bundle = NSBundle.mainBundle;
    NSString *name = [bundle objectForInfoDictionaryKey:@"CFBundleDisplayName"] ?:
        [bundle objectForInfoDictionaryKey:@"CFBundleName"] ?: NSProcessInfo.processInfo.processName;
    NSAlert *alert = [[NSAlert alloc] init];
    alert.messageText = [NSString stringWithFormat:@"Allow “%@” to use your %@?", name, devices];
    [alert addButtonWithTitle:@"Don’t Allow"];
    [alert addButtonWithTitle:@"Allow"];
    [alert beginSheetModalForWindow:webView.window completionHandler:^(NSModalResponse response) {
        decisionHandler(response == NSAlertSecondButtonReturn ? WKPermissionDecisionGrant : WKPermissionDecisionDeny);
        [alert release];
    }];
}
@end

WKWebView *oslFindWebView(NSView *view) {
    if ([view isKindOfClass:WKWebView.class]) return (WKWebView *)view;
    for (NSView *child in view.subviews) {
        WKWebView *found = oslFindWebView(child);
        if (found) return found;
    }
    return nil;
}

void oslInstallMediaPermissionDialog(void *window, const char *origin) {
    if (!window || !origin) return;
    WKWebView *webView = oslFindWebView(((NSWindow *)window).contentView);
    if (!webView) return;
    static char delegateKey;
    OSLMediaPermissionDelegate *proxy = objc_getAssociatedObject(webView, &delegateKey);
    if (!proxy) {
        proxy = [[OSLMediaPermissionDelegate alloc] init];
        proxy.original = webView.UIDelegate;
        // WKWebView's delegate is weak; tie the proxy's lifetime to this view.
        objc_setAssociatedObject(webView, &delegateKey, proxy, OBJC_ASSOCIATION_RETAIN_NONATOMIC);
        [proxy release];
    }
    proxy.origin = [NSURL URLWithString:[NSString stringWithUTF8String:origin]];
    webView.UIDelegate = proxy;
}
