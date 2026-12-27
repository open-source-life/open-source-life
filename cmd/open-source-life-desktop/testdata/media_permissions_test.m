#import "../media_permissions_darwin.m"
#include <assert.h>

@interface OriginalDelegate : NSObject <WKUIDelegate>
@property(nonatomic) BOOL forwarded;
@end
@implementation OriginalDelegate
- (void)webView:(WKWebView *)view requestMediaCapturePermissionForOrigin:(WKSecurityOrigin *)origin
    initiatedByFrame:(WKFrameInfo *)frame type:(WKMediaCaptureType)type
    decisionHandler:(void (^)(WKPermissionDecision))handler {
    self.forwarded = YES;
    handler(WKPermissionDecisionPrompt);
}
@end

@interface FakeNavigationAction : NSObject
@property(nonatomic, retain) NSURLRequest *request;
@end
@implementation FakeNavigationAction
- (void)dealloc { [_request release]; [super dealloc]; }
@end

int main(void) {
    @autoreleasepool {
        NSURL *origin = [NSURL URLWithString:@"http://127.0.0.1:44122"];
        assert(sameOrigin(@"http", @"127.0.0.1", 44122, origin));
        assert(!sameOrigin(@"http", @"127.0.0.1", 44123, origin));
        assert(!sameOrigin(@"https", @"127.0.0.1", 44122, origin));
        assert(!sameOrigin(@"http", @"example.com", 44122, origin));
        assert(!sameOrigin(nil, nil, 0, origin));

        assert(oslCanOpenExternally([NSURL URLWithString:@"http://127.0.0.1:44122/"]));
        assert(oslCanOpenExternally([NSURL URLWithString:@"https://orest.me/"]));
        assert(oslCanOpenExternally([NSURL URLWithString:@"mailto:test@example.com"]));
        assert(oslCanOpenExternally([NSURL URLWithString:@"tel:+15550100"]));
        assert(oslCanOpenExternally([NSURL URLWithString:@"obsidian://open?path=%2FUsers%2Ftest%2FVault%2FNote.md"]));
        assert(oslCanOpenExternally([NSURL URLWithString:@"obsidian://choose-vault"]));
        assert(!oslCanOpenExternally([NSURL URLWithString:@"file:///etc/passwd"]));
        assert(!oslCanOpenExternally([NSURL URLWithString:@"javascript:alert(1)"]));
        assert(!oslCanOpenExternally([NSURL URLWithString:@"http://"]));
        assert(!oslCanOpenExternally(nil));

        OSLMediaPermissionDelegate *proxy = [[OSLMediaPermissionDelegate alloc] init];
        proxy.origin = origin;
        OriginalDelegate *original = [[OriginalDelegate alloc] init];
        proxy.original = original;
        __block WKPermissionDecision decision = WKPermissionDecisionGrant;
        [proxy webView:nil requestMediaCapturePermissionForOrigin:nil initiatedByFrame:nil
            type:WKMediaCaptureTypeCameraAndMicrophone decisionHandler:^(WKPermissionDecision value) { decision = value; }];
        assert(original.forwarded);
        assert(decision == WKPermissionDecisionPrompt);

        __block NSString *opened = nil;
        proxy.openURLHandler = ^BOOL(NSURL *url) {
            opened = [url.absoluteString copy];
            return YES;
        };
        FakeNavigationAction *nav = [[FakeNavigationAction alloc] init];
        nav.request = [NSURLRequest requestWithURL:[NSURL URLWithString:@"http://127.0.0.1:44122/"]];
        WKWebView *popup = [proxy webView:nil createWebViewWithConfiguration:nil
            forNavigationAction:(WKNavigationAction *)nav windowFeatures:nil];
        assert(popup == nil);
        assert([opened isEqualToString:@"http://127.0.0.1:44122/"]);
        [opened release];
        opened = nil;

        nav.request = [NSURLRequest requestWithURL:[NSURL URLWithString:@"file:///etc/passwd"]];
        popup = [proxy webView:nil createWebViewWithConfiguration:nil
            forNavigationAction:(WKNavigationAction *)nav windowFeatures:nil];
        assert(popup == nil);
        assert(opened == nil);
        [nav release];

        proxy.original = nil;
        [proxy webView:nil requestMediaCapturePermissionForOrigin:nil initiatedByFrame:nil
            type:WKMediaCaptureTypeCamera decisionHandler:^(WKPermissionDecision value) { decision = value; }];
        assert(decision == WKPermissionDecisionPrompt);
        [proxy release];
        [original release];
        puts("Native media consent and target=_blank URL handling passed.");
    }
    return 0;
}
