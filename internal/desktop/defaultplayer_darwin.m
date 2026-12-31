#import <Cocoa/Cocoa.h>
#import <UniformTypeIdentifiers/UniformTypeIdentifiers.h>
#include <stdint.h>

extern void flowGoDefaultPlayer(uintptr_t request, char *error);

// The system names the types, so this agrees with what Finder shows.
static NSSet<UTType *> *playerTypes(void) {
    NSMutableSet<UTType *> *types = [NSMutableSet set];
    for (NSString *extension in @[@"flac", @"mp3", @"m4a", @"wav", @"aiff", @"aifc", @"ogg"]) {
        UTType *type = [UTType typeWithFilenameExtension:extension];
        if (type && !type.dynamic) [types addObject:type];
    }
    return types;
}

int flowIsDefaultPlayer(void) {
    NSString *flow = NSBundle.mainBundle.bundleIdentifier;
    if (!flow) return 0;
    for (UTType *type in playerTypes()) {
        NSURL *app = [NSWorkspace.sharedWorkspace URLForApplicationToOpenContentType:type];
        if (!app || ![[NSBundle bundleWithURL:app].bundleIdentifier isEqualToString:flow]) return 0;
    }
    return 1;
}

void flowMakeDefaultPlayer(uintptr_t request) {
    dispatch_async(dispatch_get_main_queue(), ^{
        if (!NSBundle.mainBundle.bundleIdentifier) {
            flowGoDefaultPlayer(request, "Move Flow to the Applications folder and open it from there first.");
            return;
        }
        dispatch_group_t group = dispatch_group_create();
        __block NSString *problem = nil;
        for (UTType *type in playerTypes()) {
            dispatch_group_enter(group);
            [NSWorkspace.sharedWorkspace setDefaultApplicationAtURL:NSBundle.mainBundle.bundleURL
                                                  toOpenContentType:type
                                                  completionHandler:^(NSError *error) {
                NSString *message = error.localizedDescription;
                dispatch_async(dispatch_get_main_queue(), ^{
                    if (message && !problem) problem = message;
                    dispatch_group_leave(group);
                });
            }];
        }
        dispatch_group_notify(group, dispatch_get_main_queue(), ^{
            flowGoDefaultPlayer(request, (char *)problem.UTF8String);
        });
    });
}
