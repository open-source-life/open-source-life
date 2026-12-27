//go:build darwin && desktop && cgo

#import <Cocoa/Cocoa.h>
#import <ServiceManagement/ServiceManagement.h>
#import <WebKit/WebKit.h>
#import <objc/runtime.h>
#include <stdint.h>

extern WKWebView *oslFindWebView(NSView *view);
extern void oslPlatformMessage(uintptr_t handle, const char *action, int enabled, const char *arg);

static NSString *const kOSLMenuBarEnabledKey = @"oslMenuBarStopwatchEnabled";
static NSString *const kOSLPlatformMessageName = @"oslPlatform";

static BOOL oslPlatformSameOriginParts(NSString *scheme, NSString *host, NSInteger port, NSURL *expected) {
    return expected != nil &&
        [scheme isEqualToString:expected.scheme] &&
        [host isEqualToString:expected.host] &&
        port == expected.port.integerValue;
}

int oslMenuBarEnabled(void) {
    NSUserDefaults *defaults = [NSUserDefaults standardUserDefaults];
    id raw = [defaults objectForKey:kOSLMenuBarEnabledKey];
    if (raw == nil) return 1;
    return [defaults boolForKey:kOSLMenuBarEnabledKey] ? 1 : 0;
}

void oslSetMenuBarEnabled(int enabled) {
    [[NSUserDefaults standardUserDefaults] setBool:(enabled != 0) forKey:kOSLMenuBarEnabledKey];
}

int oslLaunchAtLoginSupported(void) {
    if (@available(macOS 13.0, *)) {
        NSString *bundlePath = [[NSBundle mainBundle] bundlePath];
        return (bundlePath != nil && [bundlePath hasSuffix:@".app"]) ? 1 : 0;
    }
    return 0;
}

int oslLaunchAtLoginStatus(void) {
    if (!oslLaunchAtLoginSupported()) return 0;
    if (@available(macOS 13.0, *)) {
        SMAppServiceStatus st = [SMAppService mainAppService].status;
        if (st == SMAppServiceStatusEnabled) return 1;
        if (st == SMAppServiceStatusRequiresApproval) return 2;
    }
    return 0;
}

int oslSetLaunchAtLogin(int enabled) {
    if (!oslLaunchAtLoginSupported()) return 0;
    if (@available(macOS 13.0, *)) {
        NSError *err = nil;
        SMAppService *service = [SMAppService mainAppService];
        if (enabled != 0) {
            [service registerAndReturnError:&err];
        } else {
            [service unregisterAndReturnError:&err];
        }
        if (err != nil) {
            NSLog(@"Could not update macOS launch at login: %@", err.localizedDescription);
        }
        return oslLaunchAtLoginStatus();
    }
    return 0;
}

void oslRevealPathInFinder(const char *path) {
    if (!path || path[0] == '\0') return;
    NSString *nsPath = [NSString stringWithUTF8String:path];
    if (!nsPath) return;
    NSURL *url = [NSURL fileURLWithPath:nsPath isDirectory:YES];
    if (!url) return;
    void (^openBlock)(void) = ^{
        [[NSWorkspace sharedWorkspace] openURL:url];
    };
    if ([NSThread isMainThread]) {
        openBlock();
    } else {
        dispatch_async(dispatch_get_main_queue(), openBlock);
    }
}

void oslOpenSystemSettingsPane(const char *pane) {
    NSString *key = pane ? [NSString stringWithUTF8String:pane] : @"";
    NSString *target = @"x-apple.systempreferences:";
    if ([key isEqualToString:@"loginItems"]) {
        target = @"x-apple.systempreferences:com.apple.LoginItems-Settings.extension";
    } else if ([key isEqualToString:@"privacy"]) {
        target = @"x-apple.systempreferences:com.apple.preference.security?Privacy_Microphone";
    }
    NSURL *url = [NSURL URLWithString:target];
    if (!url) return;
    void (^openBlock)(void) = ^{
        [[NSWorkspace sharedWorkspace] openURL:url];
    };
    if ([NSThread isMainThread]) {
        openBlock();
    } else {
        dispatch_async(dispatch_get_main_queue(), openBlock);
    }
}

@interface OSLPlatformMessageHandler : NSObject <WKScriptMessageHandler>
@property(nonatomic, copy) NSURL *origin;
@property(nonatomic, assign) uintptr_t callbackHandle;
@end

@implementation OSLPlatformMessageHandler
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
        oslPlatformSameOriginParts(secOrigin.protocol, secOrigin.host, secOrigin.port, self.origin) &&
        oslPlatformSameOriginParts(pageURL.scheme, pageURL.host, pageURL.port.integerValue, self.origin);
    if (!trusted || self.callbackHandle == 0) return;
    if (![message.body isKindOfClass:NSDictionary.class]) return;

    NSDictionary *payload = (NSDictionary *)message.body;
    NSString *action = [payload[@"action"] isKindOfClass:NSString.class] ? payload[@"action"] : nil;
    if (action.length == 0) return;

    int enabled = 0;
    if ([payload[@"enabled"] isKindOfClass:NSNumber.class]) {
        enabled = [payload[@"enabled"] boolValue] ? 1 : 0;
    }
    NSString *arg = [payload[@"pane"] isKindOfClass:NSString.class] ? payload[@"pane"] : @"";
    oslPlatformMessage(self.callbackHandle, action.UTF8String, enabled, arg.UTF8String);
}
@end

void oslInstallPlatformBridge(void *window, const char *origin, uintptr_t handle) {
    if (!window || !origin) return;
    NSWindow *win = (NSWindow *)window;
    WKWebView *webView = oslFindWebView(win.contentView);
    if (!webView) return;

    static char platformHandlerKey;
    OSLPlatformMessageHandler *handler = objc_getAssociatedObject(webView, &platformHandlerKey);
    if (!handler) {
        handler = [[OSLPlatformMessageHandler alloc] init];
        [webView.configuration.userContentController addScriptMessageHandler:handler name:kOSLPlatformMessageName];
        objc_setAssociatedObject(webView, &platformHandlerKey, handler, OBJC_ASSOCIATION_RETAIN_NONATOMIC);
        [handler release];
    }
    handler.origin = [NSURL URLWithString:[NSString stringWithUTF8String:origin]];
    handler.callbackHandle = handle;
}
