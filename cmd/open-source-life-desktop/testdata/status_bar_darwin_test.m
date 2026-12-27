#import "../status_bar_darwin.m"
#include <assert.h>

static uintptr_t gLastHandle = 0;
static int gLastAction = 0;
static uintptr_t gDestroyedHandle = 0;

void oslStatusBarAction(uintptr_t handle, int action) {
    gLastHandle = handle;
    gLastAction = action;
}

void oslStatusBarDestroyed(uintptr_t handle) {
    gDestroyedHandle = handle;
}

int main(void) {
    @autoreleasepool {
        [NSApplication sharedApplication];

        CGFloat r = 0, g = 0, b = 0;
        assert(oslStatusParseHexColor(@"#0056d2", &r, &g, &b));
        assert(r < 0.01 && g > 0.33 && g < 0.35 && b > 0.82 && b < 0.83);
        assert(!oslStatusParseHexColor(@"invalid", &r, &g, &b));

        void *ctrlPtr = oslCreateStatusBar((uintptr_t)42);
        assert(ctrlPtr != NULL);
        OSLStatusBarController *ctrl = (OSLStatusBarController *)ctrlPtr;
        assert(ctrl.statusItem != nil);
        assert(ctrl.statusItem.menu == ctrl.menu);
        assert(ctrl.statusItem.button != nil);

        // Initial idle state keeps a wide label and minimum width
        assert([ctrl.statusItem.button.attributedTitle.string isEqualToString:@"No timer running"]);
        assert(ctrl.statusItem.button.imagePosition == NSImageLeft);
        assert(ctrl.statusItem.button.imageHugsTitle);
        assert(ctrl.statusItem.length == kOSLStatusMinWidth);
        assert(!ctrl.startItem.hidden);
        assert(ctrl.stopItem.hidden);

        // Transition to running state
        oslUpdateStatusBar(
            ctrlPtr,
            1,
            1,
            "0:15:07 · Deep study",
            "Deep study · Study — 0:15:07 (Today: 1h 15m)",
            "#0056d2",
            "Running · 0:15:07",
            "Deep study · Study",
            "Today: 1h 15m",
            ""
        );

        assert([ctrl.statusItem.button.attributedTitle.string isEqualToString:@"0:15:07 · Deep study"]);
        assert(ctrl.statusItem.button.imagePosition == NSImageLeft);
        assert(ctrl.statusItem.button.image != nil);
        assert(!ctrl.statusItem.button.image.isTemplate);
        assert([ctrl.statusRow.title isEqualToString:@"Running · 0:15:07"]);
        assert(!ctrl.detailRow.hidden);
        assert([ctrl.detailRow.title isEqualToString:@"Deep study · Study"]);
        assert(!ctrl.todayRow.hidden);
        assert([ctrl.todayRow.title isEqualToString:@"Today: 1h 15m"]);
        assert(!ctrl.stopItem.hidden);
        assert(!ctrl.editItem.hidden);
        assert(ctrl.startItem.hidden);
        assert(ctrl.continueItem.hidden);
        assert(ctrl.openTrackerItem.hidden);

        // Tick update reuses cached dot image
        NSImage *firstDot = ctrl.statusItem.button.image;
        oslUpdateStatusBar(
            ctrlPtr,
            1,
            1,
            "0:15:08 · Deep study",
            "Deep study · Study — 0:15:08 (Today: 1h 15m)",
            "#0056d2",
            "Running · 0:15:08",
            "Deep study · Study",
            "Today: 1h 15m",
            ""
        );
        assert(ctrl.statusItem.button.image == firstDot);
        assert([ctrl.statusItem.button.attributedTitle.string isEqualToString:@"0:15:08 · Deep study"]);

        // Running fallback when buttonTitle is empty shows untitled label
        oslUpdateStatusBar(
            ctrlPtr,
            1,
            1,
            "",
            "Untitled timer — 0:00:00",
            "#22c55e",
            "Running · 0:00:00",
            "Untitled timer",
            "",
            ""
        );
        assert([ctrl.statusItem.button.attributedTitle.string isEqualToString:@"0:00:00 · Untitled timer"]);
        assert(ctrl.statusItem.button.imagePosition == NSImageLeft);
        assert(ctrl.statusItem.length == NSVariableStatusItemLength);

        // Action dispatch
        [ctrl handleMenuItem:ctrl.stopItem];
        assert(gLastHandle == (uintptr_t)42);
        assert(gLastAction == kOSLStatusActionStop);

        // Transition back to idle with today summary and continue option
        oslUpdateStatusBar(
            ctrlPtr,
            0,
            1,
            "No timer · Today 1h 15m",
            "Stopwatch idle · Today: 1h 15m",
            "",
            "Stopwatch · Idle",
            "Last: Deep study · Study",
            "Today: 1h 15m",
            "Continue “Deep study · Study”"
        );
        assert([ctrl.statusItem.button.attributedTitle.string isEqualToString:@"No timer · Today 1h 15m"]);
        assert(ctrl.statusItem.button.image == ctrl.idleImage);
        assert(ctrl.statusItem.button.imagePosition == NSImageLeft);
        assert(ctrl.statusItem.length == NSVariableStatusItemLength);
        assert(ctrl.stopItem.hidden);
        assert(!ctrl.startItem.hidden);
        assert(!ctrl.continueItem.hidden);
        assert([ctrl.continueItem.title isEqualToString:@"Continue “Deep study · Study”"]);
        assert(!ctrl.openTrackerItem.hidden);

        // Idle fallback when buttonTitle is empty keeps minimum width and fallback text
        oslUpdateStatusBar(
            ctrlPtr,
            0,
            1,
            "",
            "Stopwatch idle",
            "",
            "Stopwatch · Idle",
            "",
            "",
            ""
        );
        assert([ctrl.statusItem.button.attributedTitle.string isEqualToString:@"No timer running"]);
        assert(ctrl.statusItem.button.imagePosition == NSImageLeft);
        assert(ctrl.statusItem.length == kOSLStatusMinWidth);

        oslDestroyStatusBar(ctrlPtr);
        assert(gDestroyedHandle == (uintptr_t)42);
        puts("Native status bar: running dot, monospaced clock, menu state transitions, action dispatch, and teardown passed.");
    }
    return 0;
}
