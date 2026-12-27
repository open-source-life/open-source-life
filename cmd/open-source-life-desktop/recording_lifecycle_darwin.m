//go:build darwin && desktop && cgo

#import <Cocoa/Cocoa.h>
#import <WebKit/WebKit.h>
#include <stdint.h>

extern WKWebView *oslFindWebView(NSView *view);
extern void oslRecordingCloseReady(uintptr_t callback, int safe);

void oslPrepareRecordingClose(void *window, uintptr_t callback) {
    WKWebView *view = window ? oslFindWebView(((NSWindow *)window).contentView) : nil;
    if (!view) { oslRecordingCloseReady(callback, 1); return; }
    // callAsyncJavaScript resolves the returned Promise; evaluateJavaScript does not.
    [view callAsyncJavaScript:@"return typeof window.oslPrepareClose === 'function' ? await window.oslPrepareClose() : true;"
        arguments:@{} inFrame:nil inContentWorld:WKContentWorld.pageWorld
        completionHandler:^(id result, NSError *error) {
            BOOL safe = !error && [result isKindOfClass:NSNumber.class] && [result boolValue];
            if (!safe && error) {
                NSLog(@"Could not finish recording before close: %@", error.localizedDescription);
            }
            oslRecordingCloseReady(callback, safe ? 1 : 0);
        }];
}
