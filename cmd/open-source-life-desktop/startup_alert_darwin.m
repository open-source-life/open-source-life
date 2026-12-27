//go:build darwin && desktop && cgo

#import <Cocoa/Cocoa.h>

void oslShowStartupError(const char *title, const char *message) {
    @autoreleasepool {
        [NSApplication sharedApplication];
        [NSApp setActivationPolicy:NSApplicationActivationPolicyRegular];
        [NSApp activateIgnoringOtherApps:YES];
        NSAlert *alert = [[NSAlert alloc] init];
        alert.alertStyle = NSAlertStyleCritical;
        alert.messageText = title ? [NSString stringWithUTF8String:title] : @"Open Source Life could not start";
        alert.informativeText = message ? [NSString stringWithUTF8String:message] : @"";
        [alert addButtonWithTitle:@"Quit"];
        [alert runModal];
    }
}
