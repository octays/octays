#include "../core_text.m"
#include "../core_render.m"
#include "../watermark_darwin.m"
#include "../native.m"
#include "../main_menu_darwin.m"
#include "../status_item_darwin.m"
#include <unistd.h>
#include <assert.h>

static int appStops;
@interface VivaIdleTestApplication : NSApplication
@end
@implementation VivaIdleTestApplication
- (void)stop:(id)sender {
    assert(viva_application_windows.count == 0 && "close the windows before stopping AppKit");
    assert(viva_status_items.count == 0 && "remove tray icons before stopping AppKit");
    appStops++;
    [super stop:sender];
}
@end

static VivaMetalView *closingView;
static NSEvent *exitEvent;
static int pointerCalls;
static int closedCalls;
static BOOL released;

void vivaTextOverlayChanged(uintptr_t callback_handle, void *view) {}
void vivaPointerEvent(uintptr_t handle, void *view, int kind, int button, int modifiers, int clickCount, double x, double y, double screenX, double screenY) {
    assert(!released || handle != 1);
    assert(kind == VIVA_POINTER_EXIT);
    pointerCalls++;
}
void vivaViewResized(uintptr_t handle, void *view, double width, double height, double scale, int live) {}
void vivaRedrawRequested(uintptr_t handle, void *view) {}
void vivaCPUSurfaceLost(uintptr_t handle, void *view) {}
void vivaKeyEvent(uintptr_t handle, void *view, int key, int modifiers, int repeat, const unsigned char *utf8, size_t utf8Length) {}
void vivaRawKeyEvent(uintptr_t handle, void *view, int key, int modifiers, int flags, unsigned int code, const unsigned char *utf8, size_t utf8Length, const unsigned char *typed, size_t typedLength) {}
void vivaWindowActivated(uintptr_t handle) {}
void vivaWindowDeactivated(uintptr_t handle, void *view) {}
void vivaFocusLost(uintptr_t handle, void *view) {}
int vivaTerminalCells(uint32_t character) { return 1; }
int vivaAccessibilityAction(uintptr_t handle, void *view, uint64_t node, int action, double number, const unsigned char *utf8, size_t utf8Length, int start, int end) { return 0; }
viva_text_line *vivaShapedLine(const unsigned char *utf8, size_t length, double size, double weight) { return viva_text_line_create(utf8, length, size, weight); }
viva_text_line *vivaShapedLineStyle(const unsigned char *utf8, size_t length, double size, double weight, int italic) { return viva_text_line_create_style(utf8, length, size, weight, italic); }
int vivaShortcutEvent(uintptr_t handle, void *view, int key, int modifiers, int repeat, const unsigned char *utf8, size_t utf8Length) { return 0; }
void vivaOpenURL(const char *url) {}
void vivaOpenFile(const char *path) {}
int vivaApplicationQuitRequested(void) { return 0; }
int vivaApplicationReopenRequested(void) { return 0; }
int vivaWindowReopenRequested(uintptr_t handle, void *view) { return 0; }
int vivaFileDropEvent(uintptr_t handle, void *view, int phase, double x, double y, const char *paths, size_t length) { return 0; }
void vivaScrollEvent(uintptr_t handle, void *view, double deltaX, double deltaY, double x, double y, int modifiers, int precise) {}
void vivaCloseRequested(uintptr_t handle, void *view) {}
void vivaFrameChanged(uintptr_t handle, void *view, double x, double y, double width, double height) {}
void vivaWindowMinimized(uintptr_t handle, void *view, int minimized) {}
void vivaWindowOccluded(uintptr_t handle, void *view, int visible) {}
void vivaWindowFullscreen(uintptr_t handle, void *view, int fullscreen) {}
int vivaPressAt(uintptr_t handle, double x, double y) { return 0; }
void vivaTextInput(uintptr_t handle, void *view, int kind, const unsigned char *utf8,
                  size_t length, int64_t start, int64_t selectedLength,
                  int64_t replacementStart, int64_t replacementLength, int command) {}
void vivaCompositionInput(uintptr_t handle, void *view, int kind, const unsigned char *utf8,
                  size_t length, int64_t start, int64_t selectedLength,
                  int64_t replacementStart, int64_t replacementLength, int command,
                  int phase, int64_t rawStart, int64_t rawLength, int hasRaw) {}
void vivaTextCompositionLost(uintptr_t handle, void *view, int reason) {}
unsigned char *vivaCopyText(uintptr_t handle, void *view, size_t *length) { *length = 0; return NULL; }

void vivaWindowClosed(uintptr_t handle) {
    assert(handle == 1);
    closedCalls++;
    released = YES;
    // AppKit may reenter input delivery as the Go window releases its handle.
    [closingView mouseExited:exitEvent];
}

static int trayQuitSelections;
static int menuUpdates;
void vivaStatusItemMenuChosen(uintptr_t handle, int id) {
    assert(handle == 42 && id == 17);
    trayQuitSelections++;
    viva_application_quit();
}
void vivaStatusItemUpdateMenu(uintptr_t handle) { menuUpdates++; }
void vivaStatusItemHovered(uintptr_t handle, int entered, float x, float y, float w, float h) {}
void vivaStatusItemClicked(uintptr_t handle, int button, float x, float y, float w, float h, int dismissed) {}

// Exercise the real AppKit loop with no input following the quit selection.
enum { directQuit, closeLastWindow, statusQuit, modalQuit };
static void testQuitDuringEventWait(int action, BOOL visibleInBackground) {
    NSWindow *window = [[NSWindow alloc] initWithContentRect:NSMakeRect(0, 0, 160, 80)
        styleMask:NSWindowStyleMaskTitled backing:NSBackingStoreBuffered defer:NO];
    window.releasedWhenClosed = NO;
    VivaAppDelegate *delegate = [[VivaAppDelegate alloc] init];
    [delegate setValue:window forKey:@"_window"];
    [delegate setValue:@YES forKey:@"_running"];
    window.delegate = delegate;
    if (visibleInBackground) {
        [window orderBack:nil];
        assert(window.isVisible);
    }
    [window release];
    viva_application_windows = [[NSMutableArray alloc] initWithObjects:delegate, nil];

    unsigned char pixels[4] = {0, 0, 0, 255};
    viva_status_icon icon = {1, pixels, 0};
    VivaStatusItem *item = viva_status_item_create("Quit test", icon, 42, 1, 1);
    assert(item != nil);
    viva_menu_entry entry = {"Quit", 17, 0, 0, 0};
    [item setMenuEntries:&entry count:1];
    NSMenu *menu = [item valueForKey:@"_menu"];

    // Begin inside an idle event wait, as with a hidden main window. Execute
    // the real status item's target/action without posting mouse or key input.
    CFRunLoopPerformBlock(CFRunLoopGetMain(), kCFRunLoopDefaultMode, ^{
        if (action == modalQuit) {
            CFRunLoopPerformBlock(CFRunLoopGetMain(), (CFStringRef)NSModalPanelRunLoopMode, ^{
                dispatch_async(dispatch_get_global_queue(QOS_CLASS_DEFAULT, 0), ^{
                    viva_application_quit();
                });
            });
            assert([NSApp runModalForWindow:window] == NSModalResponseAbort);
        } else if (action == closeLastWindow) {
            viva_application_close_window(delegate);
        } else if (action == statusQuit) {
            assert(!window.isKeyWindow);
            NSStatusItem *status = [item valueForKey:@"_item"];
            int previousUpdates = menuUpdates;
            NSTimer *choose = [NSTimer timerWithTimeInterval:0.1 repeats:NO block:^(NSTimer *timer) {
                assert(status.menu == menu && "the menu bar must own the background tracking session");
                assert(!window.isKeyWindow);
                NSMenuItem *quit = [menu itemAtIndex:0];
                [(id<NSAccessibility>)quit accessibilityPerformPress];
            }];
            [[NSRunLoop mainRunLoop] addTimer:choose forMode:NSEventTrackingRunLoopMode];
            NSEvent *rightClick = [NSEvent mouseEventWithType:NSEventTypeRightMouseUp
                location:NSZeroPoint modifierFlags:0 timestamp:0 windowNumber:0 context:nil
                eventNumber:1 clickCount:1 pressure:1];
            [item handleStatusEvent:rightClick];
            assert(menuUpdates == previousUpdates + 1);
            assert(status.menu == nil);
            assert(status.button.target == item && status.button.action == @selector(clicked:));
        } else {
            [menu performActionForItemAtIndex:0];
        }
    });
    CFRunLoopWakeUp(CFRunLoopGetMain());
    alarm(5);
    int previousStops = appStops;
    assert(viva_application_run() == 0);
    alarm(0);
    assert(appStops == previousStops + 1);
    assert(![delegate isRunning]);
    [delegate release];
}

int main(void) {
    @autoreleasepool {
        [VivaIdleTestApplication sharedApplication];
        exitEvent = [NSEvent enterExitEventWithType:NSEventTypeMouseExited
            location:NSZeroPoint modifierFlags:0 timestamp:0 windowNumber:0
            context:nil eventNumber:0 trackingNumber:0 userData:NULL];
        NSWindow *window = [[NSWindow alloc]
            initWithContentRect:NSMakeRect(0, 0, 320, 200)
                      styleMask:NSWindowStyleMaskTitled
                        backing:NSBackingStoreBuffered
                          defer:NO];
        window.releasedWhenClosed = NO;
        closingView = [[VivaMetalView alloc] initWithFrame:NSMakeRect(0, 0, 320, 200)];
        [closingView setValue:@1 forKey:@"_callbackHandle"];
        [closingView setValue:@YES forKey:@"_pointerEventsEnabled"];
        [window setContentView:closingView];
        VivaAppDelegate *delegate = [[VivaAppDelegate alloc] init];
        [delegate setValue:window forKey:@"_window"];
        [delegate setValue:@1 forKey:@"_callbackHandle"];
        [delegate setValue:@YES forKey:@"_running"];
        [window release];

        NSNotification *closing = [NSNotification notificationWithName:NSWindowWillCloseNotification object:window];
        [closingView mouseExited:exitEvent];
        assert(pointerCalls == 1);
        [delegate windowWillClose:closing];
        assert(closedCalls == 1);
        [closingView mouseExited:exitEvent];
        assert(pointerCalls == 1);
        [delegate windowWillClose:closing];
        assert(closedCalls == 1);

        // Detaching this window must not silence another window's input.
        VivaMetalView *liveView = [[VivaMetalView alloc] initWithFrame:NSMakeRect(0, 0, 320, 200)];
        [liveView setValue:@2 forKey:@"_callbackHandle"];
        [liveView setValue:@YES forKey:@"_pointerEventsEnabled"];
        [liveView mouseExited:exitEvent];
        assert(pointerCalls == 2);
        [liveView release];
        [delegate release];
        [closingView release];
        testQuitDuringEventWait(directQuit, NO);
        testQuitDuringEventWait(closeLastWindow, NO);
        testQuitDuringEventWait(statusQuit, NO);
        testQuitDuringEventWait(statusQuit, YES);
        testQuitDuringEventWait(modalQuit, NO);
        assert(trayQuitSelections == 3);
        printf("window close: last-window close and inactive tray quit stopped AppKit without further input\n");
    }
    return 0;
}

// The promised content callbacks the drag source reports to Go.
int vivaFilePromiseContent(intptr_t drag, int item, const char *path) { return 1; }
void vivaFileDragFinished(intptr_t drag) {}
