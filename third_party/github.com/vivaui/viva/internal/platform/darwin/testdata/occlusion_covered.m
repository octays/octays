#include "../core_text.m"
#include "../core_render.m"
#include "../watermark_darwin.m"
#include "../native.m"
#include "../main_menu_darwin.m"
#include <assert.h>

void vivaTextOverlayChanged(uintptr_t callback_handle, void *view) {}
void vivaPointerEvent(uintptr_t handle, void *view, int kind, int button, int modifiers, int clickCount, double x, double y, double screenX, double screenY) {}
#include "window_test_callbacks.h"

// A window that another window wholly covers is still on the active space and
// still visible, so it must keep painting: a screen share, remote desktop or
// recorder still captures it. Only a hidden, minimized or off-space window
// stops. This is what keeps a remote session from freezing on a stale frame
// when the local screen is covered (t8y2/motty#2425).
static void pump(double seconds) {
    NSDate *deadline = [NSDate dateWithTimeIntervalSinceNow:seconds];
    do {
        NSEvent *event = [NSApp nextEventMatchingMask:NSEventMaskAny
                                            untilDate:[NSDate dateWithTimeIntervalSinceNow:0.02]
                                               inMode:NSDefaultRunLoopMode
                                              dequeue:YES];
        (void)event;
        [NSApp updateWindows];
    } while ([deadline timeIntervalSinceNow] > 0);
}

static BOOL waitPaintVisible(NSWindow *window, BOOL want, double seconds) {
    NSDate *deadline = [NSDate dateWithTimeIntervalSinceNow:seconds];
    while (viva_window_paint_visible(window) != want && [deadline timeIntervalSinceNow] > 0) {
        pump(0.02);
    }
    return viva_window_paint_visible(window) == want;
}

int main(void) {
    @autoreleasepool {
        [NSApplication sharedApplication];
        [NSApp setActivationPolicy:NSApplicationActivationPolicyRegular];

        NSWindow *content = [[NSWindow alloc] initWithContentRect:NSMakeRect(320, 300, 360, 240)
                                                        styleMask:NSWindowStyleMaskTitled | NSWindowStyleMaskClosable | NSWindowStyleMaskMiniaturizable
                                                          backing:NSBackingStoreBuffered
                                                            defer:NO];
        content.releasedWhenClosed = NO;
        content.title = @"content";
        [NSApp activateIgnoringOtherApps:YES];
        [content makeKeyAndOrderFront:nil];
        if (!waitPaintVisible(content, YES, 3.0)) {
            printf("FAIL: a shown window is not paint-visible\n");
            return 1;
        }

        // A second opaque window, slightly larger, in front of content.
        NSWindow *cover = [[NSWindow alloc] initWithContentRect:NSMakeRect(300, 280, 400, 290)
                                                      styleMask:NSWindowStyleMaskTitled | NSWindowStyleMaskClosable
                                                        backing:NSBackingStoreBuffered
                                                          defer:NO];
        cover.releasedWhenClosed = NO;
        cover.title = @"cover";
        cover.backgroundColor = [NSColor blackColor];
        cover.opaque = YES;
        [cover makeKeyAndOrderFront:nil];
        [NSApp activateIgnoringOtherApps:YES];
        pump(1.0);
        if (!viva_window_paint_visible(content)) {
            printf("FAIL: a covered window stopped painting\n");
            return 1;
        }

        [content orderOut:nil];
        pump(0.6);
        if (viva_window_paint_visible(content)) {
            printf("FAIL: a hidden window still paints\n");
            return 1;
        }

        [content makeKeyAndOrderFront:nil];
        [NSApp activateIgnoringOtherApps:YES];
        pump(0.4);
        [content miniaturize:nil];
        NSDate *minDeadline = [NSDate dateWithTimeIntervalSinceNow:2.0];
        while (!content.isMiniaturized && [minDeadline timeIntervalSinceNow] > 0) {
            pump(0.02);
        }
        if (viva_window_paint_visible(content)) {
            printf("FAIL: a minimized window still paints\n");
            return 1;
        }

        [content close];
        [cover close];
        printf("occlusion covered: paints while only covered, stops when hidden or minimized\n");
    }
    return 0;
}
