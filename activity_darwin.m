#import <AppKit/AppKit.h>
#import <CoreGraphics/CoreGraphics.h>
#include <stdlib.h>

const char *frontmost_app_name(void) {
    @autoreleasepool {
        NSString *name = [[NSWorkspace sharedWorkspace] frontmostApplication].localizedName;
        return name ? strdup(name.UTF8String) : NULL;
    }
}

double seconds_since_input(void) {
    return CGEventSourceSecondsSinceLastEventType(kCGEventSourceStateCombinedSessionState,
                                                   kCGAnyInputEventType);
}
