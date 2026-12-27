// Build/run via scripts/test-recording-webkit.py. No camera or microphone access.
#import "../media_permissions_darwin.m"
#import "../recording_lifecycle_darwin.m"

static NSWindow *testWindow;
static NSString *outputDirectory;
static NSMutableArray *results;
static BOOL closeReady;

void oslRecordingCloseReady(uintptr_t callback, int safe) {
    if (!safe) { fprintf(stderr, "Native close refused finalized recording\n"); exit(1); }
    closeReady = YES;
}

@interface RecordingTest : NSObject <WKScriptMessageHandler, WKNavigationDelegate>
@end
@implementation RecordingTest
- (void)webView:(WKWebView *)view didFailProvisionalNavigation:(WKNavigation *)navigation withError:(NSError *)error {
    fprintf(stderr, "%s\n", error.localizedDescription.UTF8String); exit(1);
}
- (void)userContentController:(WKUserContentController *)controller didReceiveScriptMessage:(WKScriptMessage *)message {
    NSDictionary *value = message.body;
    if (value[@"log"]) { puts([value[@"log"] UTF8String]); fflush(stdout); return; }
    if (value[@"error"]) { fprintf(stderr, "%s\n", [value[@"error"] UTF8String]); exit(1); }
    if (value[@"close"]) { oslPrepareRecordingClose(testWindow, 0); return; }
    if (value[@"done"]) {
        if (!closeReady) { fprintf(stderr, "Native close never completed\n"); exit(1); }
        NSData *json = [NSJSONSerialization dataWithJSONObject:results options:NSJSONWritingPrettyPrinted error:nil];
        [json writeToFile:[outputDirectory stringByAppendingPathComponent:@"results.json"] atomically:YES];
        puts("WebKit capture and native close completed.");
        exit(0);
    }
    NSString *extension = [value[@"type"] containsString:@"mp4"] ? @"mp4" : @"webm";
    NSString *file = [NSString stringWithFormat:@"%@.%@", value[@"name"], extension];
    NSData *data = [[NSData alloc] initWithBase64EncodedString:value[@"data"] options:0];
    if (![data writeToFile:[outputDirectory stringByAppendingPathComponent:file] atomically:YES]) exit(1);
    NSMutableDictionary *metadata = [value mutableCopy];
    [metadata removeObjectForKey:@"data"];
    metadata[@"file"] = file;
    [results addObject:metadata];
    printf("Captured %s (%lu bytes)\n", [file UTF8String], (unsigned long)data.length);
    fflush(stdout);
}
@end

int main(int argc, const char **argv) {
    @autoreleasepool {
        if (argc != 3) return 2;
        [NSApplication sharedApplication];
        [NSApp setActivationPolicy:NSApplicationActivationPolicyAccessory];
        outputDirectory = [NSString stringWithUTF8String:argv[2]];
        results = [NSMutableArray new];
        WKWebViewConfiguration *config = [WKWebViewConfiguration new];
        if (@available(macOS 14.0, *)) config.preferences.inactiveSchedulingPolicy = WKInactiveSchedulingPolicyNone;
        config.mediaTypesRequiringUserActionForPlayback = WKAudiovisualMediaTypeNone;
        config.websiteDataStore = WKWebsiteDataStore.nonPersistentDataStore;
        RecordingTest *handler = [RecordingTest new];
        [config.userContentController addScriptMessageHandler:handler name:@"result"];
        WKWebView *view = [[WKWebView alloc] initWithFrame:NSMakeRect(0, 0, 340, 260) configuration:config];
        view.navigationDelegate = handler;
        testWindow = [[NSWindow alloc] initWithContentRect:view.frame styleMask:NSWindowStyleMaskTitled backing:NSBackingStoreBuffered defer:NO];
        testWindow.contentView = view;
        [testWindow orderFront:nil];
        [view loadRequest:[NSURLRequest requestWithURL:[NSURL URLWithString:[NSString stringWithUTF8String:argv[1]]]]];
        [NSApp run];
    }
}
