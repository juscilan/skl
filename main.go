package main

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework ApplicationServices -framework CoreGraphics -framework CoreFoundation -framework Foundation -framework Vision -framework ImageIO -framework IOKit
#import <ApplicationServices/ApplicationServices.h>
#import <CoreGraphics/CoreGraphics.h>
#import <Foundation/Foundation.h>
#import <IOKit/pwr_mgt/IOPMLib.h>
#import <Vision/Vision.h>
#include <stdbool.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>
#include <sys/sysctl.h>

// ------------------------------------------------------------------ helpers

static bool cf_str_equals(CFTypeRef v, CFStringRef needle) {
	if (!v || CFGetTypeID(v) != CFStringGetTypeID()) return false;
	CFMutableStringRef m = CFStringCreateMutableCopy(NULL, 0, (CFStringRef)v);
	if (!m) return false;
	CFStringTrimWhitespace(m);
	bool eq = CFStringCompare(m, needle, kCFCompareCaseInsensitive) == kCFCompareEqualTo;
	CFRelease(m);
	return eq;
}

static bool cf_str_contains(CFTypeRef v, CFStringRef needle) {
	if (!v || CFGetTypeID(v) != CFStringGetTypeID()) return false;
	if (CFStringGetLength(needle) == 0) return true;
	return CFStringFind((CFStringRef)v, needle, kCFCompareCaseInsensitive).location != kCFNotFound;
}

static bool element_has_text(AXUIElementRef el, CFStringRef needle, int exact) {
	CFStringRef attrs[] = {
		CFSTR("AXTitle"), CFSTR("AXDescription"), CFSTR("AXValue"),
		CFSTR("AXHelp"), CFSTR("AXIdentifier"), CFSTR("AXLabel")
	};
	int n = (int)(sizeof(attrs) / sizeof(attrs[0]));
	for (int i = 0; i < n; i++) {
		CFTypeRef v = NULL;
		if (AXUIElementCopyAttributeValue(el, attrs[i], &v) == kAXErrorSuccess && v) {
			bool hit = exact ? cf_str_equals(v, needle) : cf_str_contains(v, needle);
			CFRelease(v);
			if (hit) return true;
		}
	}
	return false;
}

static bool element_is_pressable(AXUIElementRef el) {
	CFArrayRef actions = NULL;
	bool pressable = false;
	if (AXUIElementCopyActionNames(el, &actions) == kAXErrorSuccess && actions) {
		CFIndex n = CFArrayGetCount(actions);
		for (CFIndex i = 0; i < n; i++) {
			CFStringRef a = (CFStringRef)CFArrayGetValueAtIndex(actions, i);
			if (CFStringCompare(a, kAXPressAction, 0) == kCFCompareEqualTo) {
				pressable = true;
				break;
			}
		}
		CFRelease(actions);
	}
	return pressable;
}

// Only accept real button-like controls as click targets. This prevents matching
// arbitrary text (e.g. the command line shown in a terminal, log output, a label)
// whose far-away ancestor happens to advertise a press action.
static bool role_is_clickable(AXUIElementRef el) {
	CFTypeRef r = NULL;
	if (AXUIElementCopyAttributeValue(el, kAXRoleAttribute, &r) != kAXErrorSuccess || !r) return false;
	bool ok = false;
	if (CFGetTypeID(r) == CFStringGetTypeID()) {
		CFStringRef role = (CFStringRef)r;
		CFStringRef roles[] = {
			CFSTR("AXButton"), CFSTR("AXMenuItem"), CFSTR("AXPopUpButton"),
			CFSTR("AXLink"), CFSTR("AXToggleButton"), CFSTR("AXMenuButton")
		};
		int n = (int)(sizeof(roles) / sizeof(roles[0]));
		for (int i = 0; i < n; i++) {
			if (CFStringCompare(role, roles[i], 0) == kCFCompareEqualTo) { ok = true; break; }
		}
	}
	CFRelease(r);
	return ok;
}

// If the matched text lives inside a button (common in web pages: <button><span>),
// walk up the tree until we find the pressable button-like element.
static AXUIElementRef pressable_ancestor(AXUIElementRef el) {
	AXUIElementRef cur = (AXUIElementRef)CFRetain(el);
	for (int d = 0; d < 10 && cur; d++) {
		if (element_is_pressable(cur) && role_is_clickable(cur)) return cur;
		CFTypeRef parent = NULL;
		AXUIElementRef next = NULL;
		if (AXUIElementCopyAttributeValue(cur, kAXParentAttribute, &parent) == kAXErrorSuccess && parent) {
			next = (AXUIElementRef)CFRetain(parent);
			CFRelease(parent);
		}
		CFRelease(cur);
		cur = next;
	}
	if (cur) CFRelease(cur);
	return NULL;
}

static AXUIElementRef ax_find(AXUIElementRef el, CFStringRef needle, int depth, int *budget, int exact) {
	if (!el || depth > 80 || *budget <= 0) return NULL;
	(*budget)--;

	if (element_has_text(el, needle, exact)) {
		AXUIElementRef target = pressable_ancestor(el);
		if (target) return target;
	}

	CFTypeRef children = NULL;
	if (AXUIElementCopyAttributeValue(el, kAXChildrenAttribute, &children) == kAXErrorSuccess && children) {
		if (CFGetTypeID(children) == CFArrayGetTypeID()) {
			CFArrayRef arr = (CFArrayRef)children;
			CFIndex n = CFArrayGetCount(arr);
			for (CFIndex i = 0; i < n; i++) {
				AXUIElementRef child = (AXUIElementRef)CFArrayGetValueAtIndex(arr, i);
				AXUIElementRef found = ax_find(child, needle, depth + 1, budget, exact);
				if (found) {
					CFRelease(children);
					return found;
				}
			}
		}
		CFRelease(children);
	}
	return NULL;
}

static int ax_dump_tree(AXUIElementRef el, CFStringRef needle, int depth, int *budget) {
	if (!el || depth > 80 || *budget <= 0) return 0;
	(*budget)--;
	int found = 0;

	CFStringRef attrs[] = {
		CFSTR("AXTitle"), CFSTR("AXDescription"), CFSTR("AXValue"),
		CFSTR("AXHelp"), CFSTR("AXIdentifier"), CFSTR("AXLabel")
	};
	const char *names[] = {"title", "desc", "value", "help", "id", "label"};
	int nattrs = (int)(sizeof(attrs) / sizeof(attrs[0]));

	char role[128] = "?";
	CFTypeRef roleV = NULL;
	if (AXUIElementCopyAttributeValue(el, kAXRoleAttribute, &roleV) == kAXErrorSuccess && roleV) {
		if (CFGetTypeID(roleV) == CFStringGetTypeID())
			CFStringGetCString((CFStringRef)roleV, role, sizeof(role), kCFStringEncodingUTF8);
		CFRelease(roleV);
	}

	for (int i = 0; i < nattrs; i++) {
		CFTypeRef v = NULL;
		if (AXUIElementCopyAttributeValue(el, attrs[i], &v) == kAXErrorSuccess && v) {
			if (CFGetTypeID(v) == CFStringGetTypeID() && cf_str_contains(v, needle)) {
				char buf[512] = "";
				CFStringGetCString((CFStringRef)v, buf, sizeof(buf), kCFStringEncodingUTF8);
				bool press = element_is_pressable(el);
				bool anc = false;
				AXUIElementRef p = pressable_ancestor(el);
				if (p) { anc = true; CFRelease(p); }
				printf("  AX %s %s=\"%s\" pressable=%d ancestor=%d\n", role, names[i], buf, press, anc);
				found++;
			}
			CFRelease(v);
		}
	}

	CFTypeRef children = NULL;
	if (AXUIElementCopyAttributeValue(el, kAXChildrenAttribute, &children) == kAXErrorSuccess && children) {
		if (CFGetTypeID(children) == CFArrayGetTypeID()) {
			CFArrayRef arr = (CFArrayRef)children;
			CFIndex n = CFArrayGetCount(arr);
			for (CFIndex i = 0; i < n; i++) {
				found += ax_dump_tree((AXUIElementRef)CFArrayGetValueAtIndex(arr, i), needle, depth + 1, budget);
			}
		}
		CFRelease(children);
	}
	return found;
}

static int window_pids(pid_t *pids, int max) {
	CFArrayRef windows = CGWindowListCopyWindowInfo(
		kCGWindowListOptionOnScreenOnly | kCGWindowListExcludeDesktopElements,
		kCGNullWindowID);
	if (!windows) return 0;

	int count = 0;
	CFIndex n = CFArrayGetCount(windows);
	pid_t self = getpid();
	for (CFIndex i = 0; i < n && count < max; i++) {
		CFDictionaryRef info = (CFDictionaryRef)CFArrayGetValueAtIndex(windows, i);
		CFNumberRef num = (CFNumberRef)CFDictionaryGetValue(info, kCGWindowOwnerPID);
		if (!num) continue;
		int pid = 0;
		if (!CFNumberGetValue(num, kCFNumberIntType, &pid)) continue;
		if (pid == self) continue;
		bool seen = false;
		for (int j = 0; j < count; j++) {
			if (pids[j] == pid) { seen = true; break; }
		}
		if (!seen) pids[count++] = pid;
	}
	CFRelease(windows);
	return count;
}

// 1 = pressed via accessibility, 0 = not found
static int ax_press_button(const char *title) {
	CFStringRef needle = CFStringCreateWithCString(NULL, title, kCFStringEncodingUTF8);
	if (!needle) return 0;

	pid_t pids[256];
	int n = window_pids(pids, 256);
	int result = 0;

	// Phase 1: exact matches only. This avoids pressing browser tabs / list rows
	// whose (long) titles merely contain the target word. Phase 2 falls back to
	// substring matching for labels that carry extra text.
	for (int exact = 1; exact >= 0 && result == 0; exact--) {
		for (int i = 0; i < n && result == 0; i++) {
			AXUIElementRef app = AXUIElementCreateApplication(pids[i]);
			if (!app) continue;

			// Nudge Chromium/Electron apps to build their accessibility tree.
			AXUIElementSetAttributeValue(app, CFSTR("AXEnhancedUserInterface"), kCFBooleanTrue);
			AXUIElementSetAttributeValue(app, CFSTR("AXManualAccessibility"), kCFBooleanTrue);

			int budget = 40000;
			AXUIElementRef found = ax_find(app, needle, 0, &budget, exact);
			if (found) {
				if (AXUIElementPerformAction(found, kAXPressAction) == kAXErrorSuccess) result = 1;
				CFRelease(found);
			}
			CFRelease(app);
		}
	}

	CFRelease(needle);
	return result;
}

static void ax_dump(const char *title) {
	CFStringRef needle = CFStringCreateWithCString(NULL, title, kCFStringEncodingUTF8);
	if (!needle) return;

	pid_t pids[256];
	int n = window_pids(pids, 256);
	int total = 0;
	for (int i = 0; i < n; i++) {
		AXUIElementRef app = AXUIElementCreateApplication(pids[i]);
		if (!app) continue;

		AXUIElementSetAttributeValue(app, CFSTR("AXEnhancedUserInterface"), kCFBooleanTrue);
		AXUIElementSetAttributeValue(app, CFSTR("AXManualAccessibility"), kCFBooleanTrue);

		char name[256] = "";
		CFTypeRef nm = NULL;
		if (AXUIElementCopyAttributeValue(app, kAXTitleAttribute, &nm) == kAXErrorSuccess && nm) {
			if (CFGetTypeID(nm) == CFStringGetTypeID())
				CFStringGetCString((CFStringRef)nm, name, sizeof(name), kCFStringEncodingUTF8);
			CFRelease(nm);
		}

		int before = total;
		int budget = 60000;
		total += ax_dump_tree(app, needle, 0, &budget);
		int matches = total - before;
		if (matches > 0) printf("app pid=%d name=\"%s\" matches=%d\n", (int)pids[i], name, matches);
		CFRelease(app);
	}
	printf("AX total matches=%d\n", total);
	CFRelease(needle);
}

// ------------------------------------------------------------------ clicking

static int click_at_point(double x, double y) {
	CGEventRef ev = CGEventCreate(NULL);
	if (!ev) return 0;
	CGPoint saved = CGEventGetLocation(ev);
	CFRelease(ev);

	CGPoint p = CGPointMake(x, y);
	CGEventRef down = CGEventCreateMouseEvent(NULL, kCGEventLeftMouseDown, p, kCGMouseButtonLeft);
	CGEventRef up = CGEventCreateMouseEvent(NULL, kCGEventLeftMouseUp, p, kCGMouseButtonLeft);
	if (!down || !up) {
		if (down) CFRelease(down);
		if (up) CFRelease(up);
		return 0;
	}
	CGEventSetIntegerValueField(down, kCGMouseEventClickState, 1);
	CGEventSetIntegerValueField(up, kCGMouseEventClickState, 1);
	CGEventPost(kCGHIDEventTap, down);
	usleep(20000);
	CGEventPost(kCGHIDEventTap, up);
	CFRelease(down);
	CFRelease(up);

	// Let the posted mouse-up reach the target before restoring the cursor.
	usleep(100000);
	CGWarpMouseCursorPosition(saved);
	return 1;
}

// ------------------------------------------------------------------ OCR

static pid_t parent_of(pid_t pid) {
	struct kinfo_proc info;
	int mib[4] = {CTL_KERN, KERN_PROC, KERN_PROC_PID, pid};
	size_t size = sizeof(info);
	memset(&info, 0, sizeof(info));
	if (sysctl(mib, 4, &info, &size, NULL, 0) != 0) return 0;
	return info.kp_eproc.e_ppid;
}

static int ancestor_pids(pid_t *out, int max) {
	int count = 0;
	pid_t p = getppid();
	while (p > 1 && count < max) {
		out[count++] = p;
		p = parent_of(p);
	}
	return count;
}

// True if the point falls inside a window owned by this process's ancestors
// (i.e. the terminal that launched us). Used to avoid OCR "clicking" the
// command line / log output shown in that terminal.
static bool point_in_owned_window(double x, double y, pid_t *owners, int nowners) {
	CFArrayRef windows = CGWindowListCopyWindowInfo(
		kCGWindowListOptionOnScreenOnly | kCGWindowListExcludeDesktopElements, kCGNullWindowID);
	if (!windows) return false;
	bool inside = false;
	CFIndex n = CFArrayGetCount(windows);
	for (CFIndex i = 0; i < n && !inside; i++) {
		CFDictionaryRef info = (CFDictionaryRef)CFArrayGetValueAtIndex(windows, i);
		CFNumberRef num = (CFNumberRef)CFDictionaryGetValue(info, kCGWindowOwnerPID);
		if (!num) continue;
		int pid = 0;
		if (!CFNumberGetValue(num, kCFNumberIntType, &pid)) continue;
		bool match = false;
		for (int j = 0; j < nowners; j++) if (owners[j] == pid) { match = true; break; }
		if (!match) continue;
		CFDictionaryRef b = (CFDictionaryRef)CFDictionaryGetValue(info, kCGWindowBounds);
		if (!b) continue;
		CGRect r;
		if (!CGRectMakeWithDictionaryRepresentation(b, &r)) continue;
		if (x >= r.origin.x && x < r.origin.x + r.size.width &&
		    y >= r.origin.y && y < r.origin.y + r.size.height) inside = true;
	}
	CFRelease(windows);
	return inside;
}

// Returns: 1 found (x,y set), 0 not found, -1 failed, -2 no screen image.
// When dump is non-zero, prints every recognized string and screen point instead
// of searching, and returns 1 if the screen could be read.
static int ocr_scan(const char *text, double *outX, double *outY, int dump) {
	@autoreleasepool {
		char path[256];
		snprintf(path, sizeof(path), "/tmp/sendclick-%d.png", (int)getpid());

		char cmd[512];
		snprintf(cmd, sizeof(cmd), "screencapture -x -m -o '%s' 2>/dev/null", path);
		if (system(cmd) != 0) {
			unlink(path);
			return -2;
		}

		CFURLRef url = CFURLCreateFromFileSystemRepresentation(
			NULL, (const UInt8 *)path, (CFIndex)strlen(path), false);
		CGImageSourceRef src = url ? CGImageSourceCreateWithURL(url, NULL) : NULL;
		CGImageRef img = src ? CGImageSourceCreateImageAtIndex(src, 0, NULL) : NULL;
		if (url) CFRelease(url);
		if (!img) {
			if (src) CFRelease(src);
			unlink(path);
			return -2;
		}

		CGRect bounds = CGDisplayBounds(CGMainDisplayID());

		VNImageRequestHandler *handler = [[VNImageRequestHandler alloc] initWithCGImage:img options:@{}];
		VNRecognizeTextRequest *req = [[VNRecognizeTextRequest alloc] init];
		[req setRecognitionLevel:VNRequestTextRecognitionLevelAccurate];
		[req setUsesLanguageCorrection:NO];

		NSError *err = nil;
		int result = 0;
		pid_t owners[64];
		int nowners = ancestor_pids(owners, 64);
		if (![handler performRequests:@[req] error:&err]) {
			result = -1;
		} else {
			NSString *needle = text ? [NSString stringWithUTF8String:text] : nil;
			for (VNRecognizedTextObservation *obs in [req results]) {
				VNRecognizedText *top = [[obs topCandidates:1] firstObject];
				if (!top) continue;
				CGRect bb = [obs boundingBox];
				double nx = bb.origin.x + bb.size.width / 2.0;
				double ny = 1.0 - (bb.origin.y + bb.size.height / 2.0);
				double px = bounds.origin.x + nx * bounds.size.width;
				double py = bounds.origin.y + ny * bounds.size.height;
				if (dump) {
					printf("OCR (%.0f,%.0f) \"%s\"\n", px, py, [[top string] UTF8String]);
				} else if (needle) {
					NSString *s = [top string];
					if ([s rangeOfString:needle options:NSCaseInsensitiveSearch].location != NSNotFound) {
						// Reject hits where the word is buried inside a long line (shell prompt,
						// command line, log output, status text). Real button labels are short.
						NSUInteger tl = [s length], nl = [needle length];
						if (tl <= nl * 2 + 16 && !point_in_owned_window(px, py, owners, nowners)) {
							*outX = px;
							*outY = py;
							result = 1;
							break;
						}
					}
				}
			}
		}

		[handler release];
		[req release];
		CGImageRelease(img);
		if (src) CFRelease(src);
		unlink(path);
		if (dump && result != -1) result = 1;
		return result;
	}
}

static int ocr_find(const char *text, double *outX, double *outY) {
	return ocr_scan(text, outX, outY, 0);
}

// ------------------------------------------------------------------ power

static IOPMAssertionID keep_awake_id = 0;

static int prevent_display_sleep(void) {
	if (keep_awake_id != 0) return 1;
	IOReturn r = IOPMAssertionCreateWithName(
		kIOPMAssertPreventUserIdleDisplaySleep,
		kIOPMAssertionLevelOn,
		CFSTR("send-click keeping display awake"),
		&keep_awake_id);
	if (r != kIOReturnSuccess) {
		keep_awake_id = 0;
		return 0;
	}
	return 1;
}

static void allow_display_sleep(void) {
	if (keep_awake_id != 0) {
		IOPMAssertionRelease(keep_awake_id);
		keep_awake_id = 0;
	}
}
*/
import "C"

import (
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"
	"unsafe"
)

func main() {
	delay := flag.Int("delay", 1, "seconds to wait before starting")
	interval := flag.Duration("interval", 500*time.Millisecond, "delay between clicks")
	title := flag.String("title", "Confirmar", "text/title of the button to click")
	count := flag.Int("count", 0, "stop after N clicks (0 = run forever)")
	debug := flag.Bool("debug", false, "print AX matches and all OCR text, then exit (no clicking)")
	flag.Parse()

	if C.AXIsProcessTrusted() == 0 {
		fmt.Fprintln(os.Stderr, "warning: Accessibility permission missing.")
		fmt.Fprintln(os.Stderr, "  enable it in System Settings > Privacy & Security > Accessibility, then restart.")
	}
	if C.CGPreflightScreenCaptureAccess() == false {
		fmt.Fprintln(os.Stderr, "note: Screen Recording permission is used as an OCR fallback.")
		fmt.Fprintln(os.Stderr, "  enable it in System Settings > Privacy & Security > Screen Recording.")
		C.CGRequestScreenCaptureAccess()
	}

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)

	if *debug {
		fmt.Printf("=== accessibility matches for %q ===\n", *title)
		axDebug(*title)
		fmt.Println("=== OCR text on main display ===")
		if r := ocrDebug(); r == -2 {
			fmt.Println("screen capture unavailable (grant Screen Recording).")
		}
		return
	}

	if !preventDisplaySleep() {
		fmt.Fprintln(os.Stderr, "warning: could not acquire display wake assertion.")
	} else {
		defer allowDisplaySleep()
	}

	fmt.Printf("Looking for the target button every %s. Press Ctrl+C to stop.\n", *interval)

	if *delay > 0 {
		select {
		case <-stop:
			fmt.Println("stopped.")
			return
		case <-time.After(time.Duration(*delay) * time.Second):
		}
	}

	clicks := 0
	waiting := false
	for {
		method := ""
		if axPress(*title) == 1 {
			method = "accessibility"
		} else {
			x, y, r := ocrFind(*title)
			if r == 1 {
				if clickAt(x, y) {
					method = "ocr"
				} else {
					fmt.Fprintln(os.Stderr, "failed to create mouse click events.")
				}
			} else if r == -2 {
				method = "screen-recording-missing"
			}
		}

		if method == "accessibility" || method == "ocr" {
			waiting = false
			clicks++
			fmt.Printf("clicked target button via %s (#%d)\n", method, clicks)
			if *count > 0 && clicks >= *count {
				fmt.Printf("reached %d click(s), done.\n", clicks)
				return
			}
		} else if method == "screen-recording-missing" {
			if !waiting {
				fmt.Println("standing by: target not found and screen capture is unavailable (grant Screen Recording).")
				waiting = true
			}
		} else if !waiting {
			fmt.Printf("standing by, waiting for a %q button to appear...\n", *title)
			waiting = true
		}

		select {
		case <-stop:
			fmt.Printf("\nstopped after %d click(s).\n", clicks)
			return
		case <-time.After(*interval):
		}
	}
}

func axPress(title string) int {
	cTitle := C.CString(title)
	defer C.free(unsafe.Pointer(cTitle))
	return int(C.ax_press_button(cTitle))
}

func ocrFind(text string) (float64, float64, int) {
	cText := C.CString(text)
	defer C.free(unsafe.Pointer(cText))
	var x, y C.double
	r := int(C.ocr_find(cText, &x, &y))
	return float64(x), float64(y), r
}

func clickAt(x, y float64) bool {
	return C.click_at_point(C.double(x), C.double(y)) != 0
}

func axDebug(title string) {
	c := C.CString(title)
	defer C.free(unsafe.Pointer(c))
	C.ax_dump(c)
}

func ocrDebug() int {
	var x, y C.double
	return int(C.ocr_scan(nil, &x, &y, 1))
}

func preventDisplaySleep() bool {
	return C.prevent_display_sleep() == 1
}

func allowDisplaySleep() {
	C.allow_display_sleep()
}
