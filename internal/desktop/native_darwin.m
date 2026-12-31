#import <Cocoa/Cocoa.h>
#import <objc/runtime.h>
#include <stdint.h>
#include <stdio.h>

extern void flowGoMain(uintptr_t action);
extern void flowGoOpenURL(uintptr_t request, char *error);
extern void flowGoPicker(uintptr_t request, char *path);
extern void flowGoMenuAction(char *value);
extern void flowGoPreferences(uintptr_t watcher, int dark, int reduced);

void flowMain(uintptr_t action) {
    dispatch_async(dispatch_get_main_queue(), ^{ flowGoMain(action); });
}

void flowConfigureWindow(uintptr_t view) {
    NSWindow *window = ((__bridge NSView *)(void *)view).window;
    window.titleVisibility = NSWindowTitleHidden;
    window.titlebarAppearsTransparent = YES;
    window.styleMask |= NSWindowStyleMaskFullSizeContentView;
    [window standardWindowButton:NSWindowCloseButton].hidden = NO;
    [window standardWindowButton:NSWindowMiniaturizeButton].hidden = NO;
    [window standardWindowButton:NSWindowZoomButton].hidden = NO;
}

void flowRestoreWindow(uintptr_t view) {
    NSWindow *window = ((__bridge NSView *)(void *)view).window;
    if (window.miniaturized) [window deminiaturize:nil];
}

void flowOpenURL(uintptr_t request, const char *address) {
    NSString *string = [NSString stringWithUTF8String:address];
    dispatch_async(dispatch_get_main_queue(), ^{
        NSURL *url = [NSURL URLWithString:string];
        if (!url) {
            flowGoOpenURL(request, "Invalid browser URL");
            return;
        }
        NSWorkspaceOpenConfiguration *configuration = [NSWorkspaceOpenConfiguration configuration];
        configuration.activates = YES;
        configuration.promptsUserIfNeeded = NO;
        [NSWorkspace.sharedWorkspace openURL:url configuration:configuration
                         completionHandler:^(NSRunningApplication *app, NSError *error) {
            NSString *message = error.localizedDescription;
            if (!app && !message)
                message = @"The default browser could not be opened";
            flowGoOpenURL(request, (char *)message.UTF8String);
        }];
    });
}

static NSMutableDictionary<NSNumber *, NSOpenPanel *> *panels;

void flowOpenPicker(uintptr_t request, int folder) {
    dispatch_async(dispatch_get_main_queue(), ^{
        NSOpenPanel *panel = [NSOpenPanel openPanel];
        panel.canChooseDirectories = folder;
        panel.canChooseFiles = !folder;
        panel.allowsMultipleSelection = NO;
        panel.title = folder ? @"Add Folder to Library" : @"Choose Soloist";
        if (!panels) panels = [NSMutableDictionary new];
        panels[@(request)] = panel;
        void (^finish)(NSModalResponse) = ^(NSModalResponse result) {
            NSString *path = result == NSModalResponseOK ? panel.URL.path : @"";
            [panels removeObjectForKey:@(request)];
            flowGoPicker(request, (char *)path.UTF8String);
        };
        NSWindow *window = NSApp.keyWindow;
        if (window && !window.attachedSheet) {
            [panel beginSheetModalForWindow:window completionHandler:finish];
        } else {
            [panel beginWithCompletionHandler:finish];
        }
    });
}

void flowCancelPicker(uintptr_t request) {
    dispatch_async(dispatch_get_main_queue(), ^{ [panels[@(request)] cancel:nil]; });
}

static NSMenuItem *sidebarItem, *queueItem, *fullItem, *playItem, *muteItem, *shuffleItem, *repeatItem;
static BOOL sidebarShown = YES, queueShown = NO;

@interface FlowMenuTarget : NSObject
- (void)performFlowAction:(NSMenuItem *)sender;
- (void)zoomFlowWindow:(id)sender;
@end

@implementation FlowMenuTarget
- (void)performFlowAction:(NSMenuItem *)sender {
    NSString *action = sender.representedObject;
    if ([action isEqualToString:@"toggle-sidebar"]) {
        sidebarShown = !sidebarShown;
        sidebarItem.title = sidebarShown ? @"Hide Sidebar" : @"Show Sidebar";
    } else if ([action isEqualToString:@"toggle-queue"]) {
        queueShown = !queueShown;
        queueItem.title = queueShown ? @"Hide Queue" : @"Show Queue";
    }
    flowGoMenuAction((char *)action.UTF8String);
}

- (void)zoomFlowWindow:(id)sender {
    [NSApp.keyWindow zoom:sender];
}
@end

static FlowMenuTarget *menuTarget;

static NSMenu *submenu(NSMenu *bar, NSString *title) {
    NSMenuItem *item = [[NSMenuItem alloc] initWithTitle:title action:NULL keyEquivalent:@""];
    NSMenu *menu = [[NSMenu alloc] initWithTitle:title];
    item.submenu = menu;
    [bar addItem:item];
    return menu;
}

static NSMenuItem *role(NSMenu *menu, NSString *title, NSString *key, SEL action, NSEventModifierFlags mods) {
    NSMenuItem *item = [menu addItemWithTitle:title action:action keyEquivalent:key];
    item.keyEquivalentModifierMask = mods;
    return item;
}

static NSMenuItem *flowItem(NSMenu *menu, NSString *title, NSString *key, NSString *action, NSEventModifierFlags mods) {
    NSMenuItem *item = role(menu, title, key, @selector(performFlowAction:), mods);
    item.target = menuTarget;
    item.representedObject = action;
    return item;
}

static void separator(NSMenu *menu) {
    [menu addItem:[NSMenuItem separatorItem]];
}

static BOOL reopenFlow(id self, SEL selector, NSApplication *app, BOOL visible) {
    if (!visible) flowGoMenuAction("show");
    return YES;
}

static NSApplicationTerminateReply terminateFlow(id self, SEL selector, NSApplication *app) {
    flowGoMenuAction("quit");
    return NSTerminateLater;
}

void flowInstallMenu(void) {
    const NSEventModifierFlags cmd = NSEventModifierFlagCommand, opt = NSEventModifierFlagOption;
    const NSEventModifierFlags ctrl = NSEventModifierFlagControl, shift = NSEventModifierFlagShift;
    menuTarget = [FlowMenuTarget new];
    NSMenu *bar = [NSMenu new];
    NSMenu *app = submenu(bar, @"Flow");
    flowItem(app, @"About Flow", @"", @"about", 0);
    separator(app);
    flowItem(app, @"Settings…", @",", @"settings", cmd);
    separator(app);
    NSApp.servicesMenu = submenu(app, @"Services");
    separator(app);
    role(app, @"Hide Flow", @"h", @selector(hide:), cmd);
    role(app, @"Hide Others", @"h", @selector(hideOtherApplications:), cmd | opt);
    role(app, @"Show All", @"", @selector(unhideAllApplications:), 0);
    separator(app);
    flowItem(app, @"Quit Flow", @"q", @"quit", cmd);

    NSMenu *file = submenu(bar, @"File");
    flowItem(file, @"New Playlist", @"n", @"new-playlist", cmd);
    flowItem(file, @"Add Folder to Library…", @"o", @"add-folder", cmd);
    separator(file);
    flowItem(file, @"Close Window", @"w", @"close", cmd);

    NSMenu *edit = submenu(bar, @"Edit");
    role(edit, @"Undo", @"z", NSSelectorFromString(@"undo:"), cmd);
    role(edit, @"Redo", @"z", NSSelectorFromString(@"redo:"), cmd | shift);
    separator(edit);
    role(edit, @"Cut", @"x", @selector(cut:), cmd);
    role(edit, @"Copy", @"c", @selector(copy:), cmd);
    role(edit, @"Paste", @"v", @selector(paste:), cmd);
    role(edit, @"Delete", @"", @selector(delete:), 0);
    role(edit, @"Select All", @"a", @selector(selectAll:), cmd);
    separator(edit);
    flowItem(edit, @"Find", @"f", @"search", cmd);

    NSMenu *view = submenu(bar, @"View");
    flowItem(view, @"Back", @"[", @"go-back", cmd);
    flowItem(view, @"Forward", @"]", @"go-forward", cmd);
    separator(view);
    sidebarItem = flowItem(view, @"Hide Sidebar", @"s", @"toggle-sidebar", cmd | ctrl);
    queueItem = flowItem(view, @"Show Queue", @"u", @"toggle-queue", cmd | opt);
    separator(view);
    fullItem = role(view, @"Enter Full Screen", @"f", @selector(toggleFullScreen:), cmd | ctrl);

    NSMenu *controls = submenu(bar, @"Controls");
    // Gio's key routing handles Space, so the menu does not intercept typing.
    playItem = flowItem(controls, @"Play", @"", @"toggle-play", 0);
    separator(controls);
    flowItem(controls, @"Next", @"\uF703", @"next", cmd);
    flowItem(controls, @"Previous", @"\uF702", @"previous", cmd);
    separator(controls);
    flowItem(controls, @"Increase Volume", @"\uF700", @"volume-up", cmd);
    flowItem(controls, @"Decrease Volume", @"\uF701", @"volume-down", cmd);
    muteItem = flowItem(controls, @"Mute", @"", @"toggle-mute", 0);
    separator(controls);
    shuffleItem = flowItem(controls, @"Shuffle", @"s", @"toggle-shuffle", cmd);
    repeatItem = flowItem(controls, @"Repeat", @"r", @"cycle-repeat", cmd);

    NSMenu *window = submenu(bar, @"Window");
    role(window, @"Minimize", @"m", @selector(performMiniaturize:), cmd);
    role(window, @"Zoom", @"", @selector(zoomFlowWindow:), 0).target = menuTarget;
    separator(window);
    role(window, @"Bring All to Front", @"", @selector(arrangeInFront:), 0);
    NSApp.windowsMenu = window;

    NSMenu *help = submenu(bar, @"Help");
    flowItem(help, @"Flow Help", @"", @"https://github.com/azvyae/flow#readme", 0);
    separator(help);
    flowItem(help, @"Connecting Spotify", @"", @"https://github.com/azvyae/flow/blob/main/docs/spotify.md", 0);
    flowItem(help, @"Report an Issue", @"", @"https://github.com/azvyae/flow/issues", 0);
    NSApp.helpMenu = help;
    NSApp.mainMenu = bar;

    // Gio owns the delegate. Add the optional hooks for existing app launches
    // from Finder and for termination requests from outside the menu bar.
    Class delegate = [NSApp.delegate class];
    char reopenTypes[16];
    snprintf(reopenTypes, sizeof(reopenTypes), "%s@:@%s", @encode(BOOL), @encode(BOOL));
    class_addMethod(delegate, @selector(applicationShouldHandleReopen:hasVisibleWindows:),
                    (IMP)reopenFlow, reopenTypes);
    class_addMethod(delegate, @selector(applicationShouldTerminate:),
                    (IMP)terminateFlow, "Q@:@");
}

void flowUpdateMenu(int playing, int muted, int shuffle, int repeat) {
    playItem.title = playing ? @"Pause" : @"Play";
    muteItem.title = muted ? @"Unmute" : @"Mute";
    shuffleItem.state = shuffle ? NSControlStateValueOn : NSControlStateValueOff;
    repeatItem.title = repeat == 2 ? @"Repeat One" : @"Repeat";
    repeatItem.state = repeat ? NSControlStateValueOn : NSControlStateValueOff;
}

void flowMenuFullscreen(int full) {
    fullItem.title = full ? @"Exit Full Screen" : @"Enter Full Screen";
}

static uintptr_t preferencesWatcher;
static id themeObserver, motionObserver;

static void readPreferences(void) {
    if (!preferencesWatcher) return;
    NSAppearance *appearance = NSApp.effectiveAppearance;
    NSString *match = [appearance bestMatchFromAppearancesWithNames:
                       @[NSAppearanceNameAqua, NSAppearanceNameDarkAqua]];
    flowGoPreferences(preferencesWatcher,
                      [match isEqualToString:NSAppearanceNameDarkAqua],
                      NSWorkspace.sharedWorkspace.accessibilityDisplayShouldReduceMotion);
}

void flowWatchPreferences(uintptr_t watcher) {
    preferencesWatcher = watcher;
    themeObserver = [[NSDistributedNotificationCenter defaultCenter]
                     addObserverForName:@"AppleInterfaceThemeChangedNotification"
                     object:nil queue:NSOperationQueue.mainQueue usingBlock:^(NSNotification *note) {
        dispatch_async(dispatch_get_main_queue(), ^{ readPreferences(); });
    }];
    motionObserver = [NSWorkspace.sharedWorkspace.notificationCenter
                      addObserverForName:NSWorkspaceAccessibilityDisplayOptionsDidChangeNotification
                      object:nil queue:NSOperationQueue.mainQueue usingBlock:^(NSNotification *note) {
        readPreferences();
    }];
    readPreferences();
}

void flowStopPreferences(void) {
    preferencesWatcher = 0;
    [[NSDistributedNotificationCenter defaultCenter] removeObserver:themeObserver];
    [NSWorkspace.sharedWorkspace.notificationCenter removeObserver:motionObserver];
    themeObserver = nil;
    motionObserver = nil;
}
