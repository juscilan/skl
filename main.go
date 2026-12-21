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

static bool ax_role_equals(AXUIElementRef el, CFStringRef expected) {
	CFTypeRef r = NULL;
	if (AXUIElementCopyAttributeValue(el, kAXRoleAttribute, &r) != kAXErrorSuccess || !r) return false;
	bool ok = (CFGetTypeID(r) == CFStringGetTypeID()) &&
		(CFStringCompare((CFStringRef)r, expected, 0) == kCFCompareEqualTo);
	CFRelease(r);
	return ok;
}

static bool ax_is_true(AXUIElementRef el, CFStringRef attr) {
	CFTypeRef v = NULL;
	bool res = false;
	if (AXUIElementCopyAttributeValue(el, attr, &v) == kAXErrorSuccess && v) {
		if (CFGetTypeID(v) == CFBooleanGetTypeID())
			res = CFBooleanGetValue((CFBooleanRef)v);
		CFRelease(v);
	}
	return res;
}

static bool ax_get_rect(AXUIElementRef el, CGRect *out) {
	CFTypeRef posV = NULL, sizeV = NULL;
	CGPoint pt = CGPointZero;
	CGSize sz = CGSizeZero;
	bool ok = false;
	if (AXUIElementCopyAttributeValue(el, kAXPositionAttribute, &posV) == kAXErrorSuccess && posV &&
	    AXUIElementCopyAttributeValue(el, kAXSizeAttribute, &sizeV) == kAXErrorSuccess && sizeV) {
		if (CFGetTypeID(posV) == AXValueGetTypeID() && CFGetTypeID(sizeV) == AXValueGetTypeID()) {
			ok = AXValueGetValue((AXValueRef)posV, kAXValueCGPointType, &pt) &&
			     AXValueGetValue((AXValueRef)sizeV, kAXValueCGSizeType, &sz);
		}
	}
	if (posV) CFRelease(posV);
	if (sizeV) CFRelease(sizeV);
	if (ok) *out = CGRectMake(pt.x, pt.y, sz.width, sz.height);
	return ok;
}

static bool ax_webarea_visible(AXUIElementRef el) {
	if (ax_is_true(el, CFSTR("AXHidden"))) return false;
	CFTypeRef sizeV = NULL;
	if (AXUIElementCopyAttributeValue(el, kAXSizeAttribute, &sizeV) == kAXErrorSuccess && sizeV) {
		CGSize sz = CGSizeZero;
		bool hasSize = (CFGetTypeID(sizeV) == AXValueGetTypeID()) &&
			AXValueGetValue((AXValueRef)sizeV, kAXValueCGSizeType, &sz);
		CFRelease(sizeV);
		if (hasSize && (sz.width <= 1.0 || sz.height <= 1.0)) return false;
	}
	return true;
}

static bool url_matches_domain(CFTypeRef val, const char *domain_cstr) {
	if (!domain_cstr || domain_cstr[0] == '\0') return true;
	if (!val) return false;

	@autoreleasepool {
		NSURL *url = nil;
		CFTypeID tid = CFGetTypeID(val);
		if (tid == CFURLGetTypeID()) {
			url = (NSURL *)val;
		} else if (tid == CFStringGetTypeID()) {
			NSString *s = [(NSString *)val stringByTrimmingCharactersInSet:
				[NSCharacterSet whitespaceAndNewlineCharacterSet]];
			if ([s length] == 0) return false;
			url = [NSURL URLWithString:s];
		} else {
			return false;
		}
		if (!url) return false;

		NSString *scheme = [[url scheme] lowercaseString];
		if (![scheme isEqualToString:@"http"] && ![scheme isEqualToString:@"https"]) {
			return false;
		}
		NSString *host = [[url host] lowercaseString];
		if (!host || [host length] == 0) return false;

		NSString *domain = [[NSString stringWithUTF8String:domain_cstr] lowercaseString];
		if ([host isEqualToString:domain]) return true;
		NSString *suffix = [@"." stringByAppendingString:domain];
		return [host hasSuffix:suffix];
	}
}

static int url_str_matches_domain(const char *raw_url, const char *domain) {
	if (!raw_url) return 0;
	CFStringRef s = CFStringCreateWithCString(NULL, raw_url, kCFStringEncodingUTF8);
	if (!s) return 0;
	bool ok = url_matches_domain(s, domain);
	CFRelease(s);
	return ok ? 1 : 0;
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

static void ax_collect_webareas(AXUIElementRef el, const char *domain, int depth, int *budget,
                                AXUIElementRef *out, int *out_count, int max_out) {
	if (!el || depth > 40 || *budget <= 0 || *out_count >= max_out) return;
	(*budget)--;

	if (ax_role_equals(el, CFSTR("AXWebArea"))) {
		if (ax_webarea_visible(el)) {
			CFTypeRef urlVal = NULL;
			if (AXUIElementCopyAttributeValue(el, kAXURLAttribute, &urlVal) == kAXErrorSuccess && urlVal) {
				if (url_matches_domain(urlVal, domain)) {
					out[(*out_count)++] = (AXUIElementRef)CFRetain(el);
				}
				CFRelease(urlVal);
			}
		}
		// Stop at top-level AXWebArea so embedded iframes do not match.
		return;
	}

	if (ax_role_equals(el, CFSTR("AXToolbar")) || ax_role_equals(el, CFSTR("AXMenuBar"))) {
		return;
	}

	CFTypeRef children = NULL;
	if (AXUIElementCopyAttributeValue(el, kAXChildrenAttribute, &children) == kAXErrorSuccess && children) {
		if (CFGetTypeID(children) == CFArrayGetTypeID()) {
			CFArrayRef arr = (CFArrayRef)children;
			CFIndex n = CFArrayGetCount(arr);
			for (CFIndex i = 0; i < n && *budget > 0 && *out_count < max_out; i++) {
				ax_collect_webareas((AXUIElementRef)CFArrayGetValueAtIndex(arr, i),
					domain, depth + 1, budget, out, out_count, max_out);
			}
		}
		CFRelease(children);
	}
}

static bool ax_window_matches_domain(AXUIElementRef win, const char *domain,
                                     AXUIElementRef *webareas, int *n_webareas, int max_webareas) {
	*n_webareas = 0;
	if (ax_is_true(win, CFSTR("AXMinimized"))) return false;

	int budget = 8000;
	ax_collect_webareas(win, domain, 0, &budget, webareas, n_webareas, max_webareas);
	if (*n_webareas > 0) return true;

	CFTypeRef doc = NULL;
	bool docMatch = false;
	if (AXUIElementCopyAttributeValue(win, kAXDocumentAttribute, &doc) == kAXErrorSuccess && doc) {
		docMatch = url_matches_domain(doc, domain);
		CFRelease(doc);
	}
	return docMatch;
}

static AXUIElementRef ax_find_dialog_match(AXUIElementRef el, CFStringRef needle, int depth, int *budget, int exact) {
	if (!el || depth > 3 || *budget <= 0) return NULL;
	(*budget)--;

	if (depth > 0 && (ax_role_equals(el, CFSTR("AXSheet")) || ax_role_equals(el, CFSTR("AXDialog")))) {
		return ax_find(el, needle, 0, budget, exact);
	}

	CFTypeRef children = NULL;
	if (AXUIElementCopyAttributeValue(el, kAXChildrenAttribute, &children) == kAXErrorSuccess && children) {
		if (CFGetTypeID(children) == CFArrayGetTypeID()) {
			CFArrayRef arr = (CFArrayRef)children;
			CFIndex n = CFArrayGetCount(arr);
			for (CFIndex i = 0; i < n; i++) {
				AXUIElementRef found = ax_find_dialog_match(
					(AXUIElementRef)CFArrayGetValueAtIndex(arr, i), needle, depth + 1, budget, exact);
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

// 1 = pressed via accessibility, 0 = not found
static int ax_press_button(const char *title, const char *domain) {
	CFStringRef needle = CFStringCreateWithCString(NULL, title, kCFStringEncodingUTF8);
	if (!needle) return 0;

	bool hasDomain = (domain != NULL && domain[0] != '\0');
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

			if (!hasDomain) {
				int budget = 40000;
				AXUIElementRef found = ax_find(app, needle, 0, &budget, exact);
				if (found) {
					if (AXUIElementPerformAction(found, kAXPressAction) == kAXErrorSuccess) result = 1;
					CFRelease(found);
				}
			} else {
				CFTypeRef winsRef = NULL;
				if (AXUIElementCopyAttributeValue(app, kAXWindowsAttribute, &winsRef) == kAXErrorSuccess && winsRef) {
					if (CFGetTypeID(winsRef) == CFArrayGetTypeID()) {
						CFArrayRef wins = (CFArrayRef)winsRef;
						CFIndex nw = CFArrayGetCount(wins);
						for (CFIndex w = 0; w < nw && result == 0; w++) {
							AXUIElementRef win = (AXUIElementRef)CFArrayGetValueAtIndex(wins, w);
							AXUIElementRef webareas[16];
							int nwa = 0;
							if (!ax_window_matches_domain(win, domain, webareas, &nwa, 16)) continue;

							int budget = 40000;
							AXUIElementRef found = NULL;
							for (int k = 0; k < nwa && !found; k++) {
								found = ax_find(webareas[k], needle, 0, &budget, exact);
							}
							if (!found) {
								found = ax_find_dialog_match(win, needle, 0, &budget, exact);
							}
							for (int k = 0; k < nwa; k++) CFRelease(webareas[k]);

							if (found) {
								if (AXUIElementPerformAction(found, kAXPressAction) == kAXErrorSuccess) result = 1;
								CFRelease(found);
							}
						}
					}
					CFRelease(winsRef);
				}
			}
			CFRelease(app);
		}
	}

	CFRelease(needle);
	return result;
}

// Presses an X/close button inside a dialog, sheet or the matching web page.
// Window chrome (tabs, native close buttons) is deliberately not searched.
static int ax_press_close_button(const char *title, const char *domain) {
	CFStringRef needle = CFStringCreateWithCString(NULL, title, kCFStringEncodingUTF8);
	if (!needle) return 0;

	bool hasDomain = (domain != NULL && domain[0] != '\0');
	pid_t pids[256];
	int n = window_pids(pids, 256);
	int result = 0;

	for (int i = 0; i < n && result == 0; i++) {
		AXUIElementRef app = AXUIElementCreateApplication(pids[i]);
		if (!app) continue;

		AXUIElementSetAttributeValue(app, CFSTR("AXEnhancedUserInterface"), kCFBooleanTrue);
		AXUIElementSetAttributeValue(app, CFSTR("AXManualAccessibility"), kCFBooleanTrue);

		CFTypeRef winsRef = NULL;
		if (AXUIElementCopyAttributeValue(app, kAXWindowsAttribute, &winsRef) != kAXErrorSuccess || !winsRef) {
			CFRelease(app);
			continue;
		}
		if (CFGetTypeID(winsRef) == CFArrayGetTypeID()) {
			CFArrayRef wins = (CFArrayRef)winsRef;
			CFIndex nw = CFArrayGetCount(wins);
			for (CFIndex w = 0; w < nw && result == 0; w++) {
				AXUIElementRef win = (AXUIElementRef)CFArrayGetValueAtIndex(wins, w);
				AXUIElementRef webareas[16];
				int nwa = 0;
				if (hasDomain && !ax_window_matches_domain(win, domain, webareas, &nwa, 16)) continue;

				int budget = 40000;
				AXUIElementRef found = NULL;
				for (int k = 0; k < nwa && !found; k++) {
					found = ax_find(webareas[k], needle, 0, &budget, 1);
				}
				if (!found) found = ax_find_dialog_match(win, needle, 0, &budget, 1);
				for (int k = 0; k < nwa; k++) CFRelease(webareas[k]);

				if (found) {
					if (AXUIElementPerformAction(found, kAXPressAction) == kAXErrorSuccess) result = 1;
					CFRelease(found);
				}
			}
		}
		CFRelease(winsRef);
		CFRelease(app);
	}

	CFRelease(needle);
	return result;
}

static void ax_dump(const char *title, const char *domain) {
	CFStringRef needle = CFStringCreateWithCString(NULL, title, kCFStringEncodingUTF8);
	if (!needle) return;

	bool hasDomain = (domain != NULL && domain[0] != '\0');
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
		if (!hasDomain) {
			int budget = 60000;
			total += ax_dump_tree(app, needle, 0, &budget);
		} else {
			CFTypeRef winsRef = NULL;
			if (AXUIElementCopyAttributeValue(app, kAXWindowsAttribute, &winsRef) == kAXErrorSuccess && winsRef) {
				if (CFGetTypeID(winsRef) == CFArrayGetTypeID()) {
					CFArrayRef wins = (CFArrayRef)winsRef;
					CFIndex nw = CFArrayGetCount(wins);
					for (CFIndex w = 0; w < nw; w++) {
						AXUIElementRef win = (AXUIElementRef)CFArrayGetValueAtIndex(wins, w);
						AXUIElementRef webareas[16];
						int nwa = 0;
						if (!ax_window_matches_domain(win, domain, webareas, &nwa, 16)) continue;
						printf("matched window pid=%d app=\"%s\" webareas=%d\n", (int)pids[i], name, nwa);
						int budget = 60000;
						for (int k = 0; k < nwa; k++) {
							total += ax_dump_tree(webareas[k], needle, 0, &budget);
							CFRelease(webareas[k]);
						}
					}
				}
				CFRelease(winsRef);
			}
		}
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
	usleep(2000);
	CGEventPost(kCGHIDEventTap, up);
	CFRelease(down);
	CFRelease(up);

	// Let the posted mouse-up reach the target before restoring the cursor.
	usleep(10000);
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

typedef struct {
	pid_t pid;
	CGRect rect;
} DomainRect;

static int collect_domain_rects(const char *domain, DomainRect *out, int max_out) {
	if (!domain || domain[0] == '\0') return 0;
	pid_t pids[256];
	int n = window_pids(pids, 256);
	int count = 0;
	for (int i = 0; i < n && count < max_out; i++) {
		AXUIElementRef app = AXUIElementCreateApplication(pids[i]);
		if (!app) continue;

		AXUIElementSetAttributeValue(app, CFSTR("AXEnhancedUserInterface"), kCFBooleanTrue);
		AXUIElementSetAttributeValue(app, CFSTR("AXManualAccessibility"), kCFBooleanTrue);

		CFTypeRef winsRef = NULL;
		if (AXUIElementCopyAttributeValue(app, kAXWindowsAttribute, &winsRef) == kAXErrorSuccess && winsRef) {
			if (CFGetTypeID(winsRef) == CFArrayGetTypeID()) {
				CFArrayRef wins = (CFArrayRef)winsRef;
				CFIndex nw = CFArrayGetCount(wins);
				for (CFIndex w = 0; w < nw && count < max_out; w++) {
					AXUIElementRef win = (AXUIElementRef)CFArrayGetValueAtIndex(wins, w);
					AXUIElementRef webareas[16];
					int nwa = 0;
					bool match = ax_window_matches_domain(win, domain, webareas, &nwa, 16);
					for (int k = 0; k < nwa; k++) CFRelease(webareas[k]);
					if (!match) continue;

					CGRect r;
					if (ax_get_rect(win, &r) && r.size.width > 1.0 && r.size.height > 1.0) {
						out[count].pid = pids[i];
						out[count].rect = r;
						count++;
					}
				}
			}
			CFRelease(winsRef);
		}
		CFRelease(app);
	}
	return count;
}

static bool point_in_visible_domain_window(double x, double y, const DomainRect *rects, int nrects) {
	if (nrects <= 0) return false;
	CGPoint pt = CGPointMake(x, y);
	bool inAny = false;
	for (int i = 0; i < nrects; i++) {
		if (CGRectContainsPoint(rects[i].rect, pt)) {
			inAny = true;
			break;
		}
	}
	if (!inAny) return false;

	CFArrayRef windows = CGWindowListCopyWindowInfo(
		kCGWindowListOptionOnScreenOnly | kCGWindowListExcludeDesktopElements, kCGNullWindowID);
	if (!windows) return false;

	bool visibleMatch = false;
	CFIndex n = CFArrayGetCount(windows);
	for (CFIndex i = 0; i < n; i++) {
		CFDictionaryRef info = (CFDictionaryRef)CFArrayGetValueAtIndex(windows, i);
		CFNumberRef layerNum = (CFNumberRef)CFDictionaryGetValue(info, kCGWindowLayer);
		int layer = 0;
		if (layerNum && CFNumberGetValue(layerNum, kCFNumberIntType, &layer) && layer != 0) continue;

		CFNumberRef alphaNum = (CFNumberRef)CFDictionaryGetValue(info, kCGWindowAlpha);
		double alpha = 1.0;
		if (alphaNum && CFNumberGetValue(alphaNum, kCFNumberDoubleType, &alpha) && alpha <= 0.01) continue;

		CFDictionaryRef b = (CFDictionaryRef)CFDictionaryGetValue(info, kCGWindowBounds);
		if (!b) continue;
		CGRect r;
		if (!CGRectMakeWithDictionaryRepresentation(b, &r)) continue;
		if (!CGRectContainsPoint(r, pt)) continue;

		// First (topmost) normal window covering (x, y) must belong to a matching domain window.
		CFNumberRef pidNum = (CFNumberRef)CFDictionaryGetValue(info, kCGWindowOwnerPID);
		int pid = 0;
		if (pidNum && CFNumberGetValue(pidNum, kCFNumberIntType, &pid)) {
			for (int k = 0; k < nrects; k++) {
				if (rects[k].pid == pid && CGRectContainsPoint(rects[k].rect, pt)) {
					visibleMatch = true;
					break;
				}
			}
		}
		break;
	}
	CFRelease(windows);
	return visibleMatch;
}

// Slowly scrolls down inside a visible window on the target domain. Each wheel
// event is small and spaced out so the feed has time to load while we look for
// action buttons. The cursor is restored afterwards.
static int scroll_slowly(const char *domain) {
	DomainRect rects[64];
	int nrects = 0;
	CGRect target;

	if (domain && domain[0] != '\0') {
		nrects = collect_domain_rects(domain, rects, 64);
		if (nrects <= 0) return 0;
		target = rects[0].rect;
	} else {
		target = CGDisplayBounds(CGMainDisplayID());
	}
	if (target.size.width <= 1.0 || target.size.height <= 1.0) return 0;

	CGEventRef ev = CGEventCreate(NULL);
	if (!ev) return 0;
	CGPoint saved = CGEventGetLocation(ev);
	CFRelease(ev);

	CGPoint p = CGPointMake(target.origin.x + target.size.width * 0.5,
	                        target.origin.y + target.size.height * 0.5);
	if (nrects > 0 && !point_in_visible_domain_window(p.x, p.y, rects, nrects)) return 0;

	CGWarpMouseCursorPosition(p);
	usleep(20000);

	for (int i = 0; i < 12; i++) {
		CGEventRef wheel = CGEventCreateScrollWheelEvent(NULL, kCGScrollEventUnitPixel, 1, -3);
		if (!wheel) {
			CGWarpMouseCursorPosition(saved);
			return 0;
		}
		CGEventSetLocation(wheel, p);
		CGEventPost(kCGHIDEventTap, wheel);
		CFRelease(wheel);
		usleep(40000);
	}

	usleep(100000);
	CGWarpMouseCursorPosition(saved);
	return 1;
}

// Sites CSS-elide button labels ("Adicionar aos amigos" renders as
// "Adicionar aos ami..."), so OCR can see a truncated form of the full text.
// Accept a normal substring match, or a prefix match when either side ends in
// an ellipsis. Short strings are excluded so unrelated text is not matched.
static bool ocr_text_matches(NSString *observed, NSString *needle, int exact) {
	NSCharacterSet *trim = [NSCharacterSet characterSetWithCharactersInString:@" \t\n\r.…"];
	if (exact) {
		NSString *a = [observed stringByTrimmingCharactersInSet:trim];
		NSString *b = [needle stringByTrimmingCharactersInSet:trim];
		return [a caseInsensitiveCompare:b] == NSOrderedSame;
	}
	if ([observed rangeOfString:needle options:NSCaseInsensitiveSearch].location != NSNotFound) return true;

	NSString *a = [observed stringByTrimmingCharactersInSet:trim];
	NSString *b = [needle stringByTrimmingCharactersInSet:trim];
	if ([a length] < 8 || [b length] < 8) return false;
	NSUInteger n = [a length] < [b length] ? [a length] : [b length];
	return [[a substringToIndex:n] caseInsensitiveCompare:[b substringToIndex:n]] == NSOrderedSame;
}

// Returns: 1 found (x,y set), 0 not found, -1 failed, -2 no screen image.
// When dump is non-zero, prints every recognized string and screen point instead
// of searching, and returns 1 if the screen could be read. With exact set, only
// a whole recognized string equal to the needle matches (used for "X" buttons).
static int ocr_scan(const char *text, double *outX, double *outY, int dump, const char *domain, int exact) {
	@autoreleasepool {
		bool hasDomain = (domain != NULL && domain[0] != '\0');
		DomainRect domainRects[64];
		int nDomainRects = 0;
		if (hasDomain) {
			nDomainRects = collect_domain_rects(domain, domainRects, 64);
			if (!dump && nDomainRects == 0) {
				return 0;
			}
		}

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
					const char *tag = (hasDomain && point_in_visible_domain_window(px, py, domainRects, nDomainRects)) ? " [domain]" : "";
					printf("OCR (%.0f,%.0f)%s \"%s\"\n", px, py, tag, [[top string] UTF8String]);
				} else if (needle) {
					NSString *s = [top string];
					if (ocr_text_matches(s, needle, exact)) {
						// Reject hits where the word is buried inside a long line (shell prompt,
						// command line, log output, status text). Real button labels are short.
						NSUInteger tl = [s length], nl = [needle length];
						if (tl <= nl * 2 + 16 &&
						    !point_in_owned_window(px, py, owners, nowners) &&
						    (!hasDomain || point_in_visible_domain_window(px, py, domainRects, nDomainRects))) {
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

static int ocr_find(const char *text, double *outX, double *outY, const char *domain) {
	return ocr_scan(text, outX, outY, 0, domain, 0);
}

static int ocr_find_exact(const char *text, double *outX, double *outY, const char *domain) {
	return ocr_scan(text, outX, outY, 0, domain, 1);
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
	"strings"
	"syscall"
	"time"
	"unsafe"
)

func normalizeDomain(raw string) string {
	d := strings.TrimSpace(strings.ToLower(raw))
	if d == "" {
		return ""
	}
	if i := strings.Index(d, "://"); i >= 0 {
		d = d[i+3:]
	}
	if i := strings.IndexAny(d, "/?#"); i >= 0 {
		d = d[:i]
	}
	if i := strings.IndexByte(d, ':'); i >= 0 {
		d = d[:i]
	}
	d = strings.TrimPrefix(d, "www.")
	return strings.Trim(d, ".")
}

type titlesFlag struct {
	values   []string
	provided bool
}

func (f *titlesFlag) String() string {
	if f == nil {
		return ""
	}
	return strings.Join(f.values, ", ")
}

func (f *titlesFlag) Set(value string) error {
	if !f.provided {
		f.values = nil
		f.provided = true
	}
	f.values = append(f.values, value)
	return nil
}

func quoteTitles(titles []string) string {
	quoted := make([]string, len(titles))
	for i, t := range titles {
		quoted[i] = fmt.Sprintf("%q", t)
	}
	if len(quoted) < 2 {
		return strings.Join(quoted, "")
	}
	return strings.Join(quoted[:len(quoted)-1], ", ") + " or " + quoted[len(quoted)-1]
}

func main() {
	delay := flag.Int("delay", 1, "seconds to wait before starting")
	interval := flag.Duration("interval", 500*time.Millisecond, "delay between clicks")
	titles := &titlesFlag{values: []string{"Confirmar", "Adicionar aos"}}
	flag.Var(titles, "title", "text/title of a button to click (repeatable; defaults: Confirmar, Adicionar aos)")
	closeEnabled := flag.Bool("close", true, "close message boxes by clicking their X button")
	closeTitles := &titlesFlag{values: []string{"X", "Fechar", "Close"}}
	flag.Var(closeTitles, "close-title", "text of the close/X button (repeatable; defaults: X, Fechar, Close)")
	domainFlag := flag.String("domain", "facebook.com", "only click inside browser windows on this domain (empty = any)")
	count := flag.Int("count", 0, "stop after N clicks (0 = run forever)")
	debug := flag.Bool("debug", false, "print AX matches and all OCR text, then exit (no clicking)")
	flag.Parse()

	domain := normalizeDomain(*domainFlag)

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
		for _, title := range titles.values {
			if domain != "" {
				fmt.Printf("=== accessibility matches for %q (domain: %q) ===\n", title, domain)
			} else {
				fmt.Printf("=== accessibility matches for %q ===\n", title)
			}
			axDebug(title, domain)
		}
		fmt.Println("=== OCR text on main display ===")
		if r := ocrDebug(domain); r == -2 {
			fmt.Println("screen capture unavailable (grant Screen Recording).")
		}
		return
	}

	if !preventDisplaySleep() {
		fmt.Fprintln(os.Stderr, "warning: could not acquire display wake assertion.")
	} else {
		defer allowDisplaySleep()
	}

	targets := quoteTitles(titles.values)
	if domain != "" {
		fmt.Printf("Looking for %s every %s (domain: %s). Press Ctrl+C to stop.\n", targets, *interval, domain)
	} else {
		fmt.Printf("Looking for %s every %s. Press Ctrl+C to stop.\n", targets, *interval)
	}

	if *delay > 0 {
		select {
		case <-stop:
			fmt.Println("stopped.")
			return
		case <-time.After(time.Duration(*delay) * time.Second):
		}
	}

	clicks := 0
	lastStatus := ""
	for {
		clickedThisPass := false
		closedThisPass := false
		scrolledThisPass := false
		screenMissing := false
		for _, title := range titles.values {
			method := pressTarget(title, domain)
			switch method {
			case "accessibility", "ocr":
				clickedThisPass = true
				lastStatus = ""
				clicks++
				fmt.Printf("clicked %q via %s (#%d)\n", title, method, clicks)
				if *count > 0 && clicks >= *count {
					fmt.Printf("reached %d click(s), done.\n", clicks)
					return
				}
			case "screen-recording-missing":
				screenMissing = true
			}
		}

		if shouldPressClose(clickedThisPass, screenMissing, *closeEnabled) {
			method, title := pressClose(domain, closeTitles.values)
			switch method {
			case "accessibility", "ocr":
				closedThisPass = true
				lastStatus = ""
				clicks++
				fmt.Printf("closed message box via %q using %s (#%d)\n", title, method, clicks)
				if *count > 0 && clicks >= *count {
					fmt.Printf("reached %d click(s), done.\n", clicks)
					return
				}
			case "screen-recording-missing":
				screenMissing = true
			}
		}

		if shouldScroll(clickedThisPass, closedThisPass) && scrollPage(domain) {
			scrolledThisPass = true
			lastStatus = ""
		}

		switch {
		case clickedThisPass:
		case closedThisPass:
		case screenMissing:
			if lastStatus != "screen-recording-missing" {
				fmt.Println("targets not found and screen capture is unavailable (grant Screen Recording); scrolling anyway.")
				lastStatus = "screen-recording-missing"
			}
		case scrolledThisPass:
			if lastStatus != "scrolling" {
				fmt.Println("scrolling slowly, looking for action buttons...")
				lastStatus = "scrolling"
			}
		default:
			if lastStatus != "waiting" {
				if domain != "" {
					fmt.Printf("standing by, waiting for %s on %s to appear...\n", targets, domain)
				} else {
					fmt.Printf("standing by, waiting for %s to appear...\n", targets)
				}
				lastStatus = "waiting"
			}
		}

		select {
		case <-stop:
			fmt.Printf("\nstopped after %d click(s).\n", clicks)
			return
		case <-time.After(*interval):
		}
	}
}

func pressTarget(title, domain string) string {
	if axPress(title, domain) == 1 {
		return "accessibility"
	}
	x, y, r := ocrFind(title, domain)
	if r == 1 {
		if clickAt(x, y) {
			return "ocr"
		}
		fmt.Fprintln(os.Stderr, "failed to create mouse click events.")
		return ""
	}
	if r == -2 {
		return "screen-recording-missing"
	}
	return ""
}

func axPress(title, domain string) int {
	cTitle := C.CString(title)
	defer C.free(unsafe.Pointer(cTitle))
	cDomain := C.CString(domain)
	defer C.free(unsafe.Pointer(cDomain))
	return int(C.ax_press_button(cTitle, cDomain))
}

func ocrFind(text, domain string) (float64, float64, int) {
	cText := C.CString(text)
	defer C.free(unsafe.Pointer(cText))
	cDomain := C.CString(domain)
	defer C.free(unsafe.Pointer(cDomain))
	var x, y C.double
	r := int(C.ocr_find(cText, &x, &y, cDomain))
	return float64(x), float64(y), r
}

func clickAt(x, y float64) bool {
	return C.click_at_point(C.double(x), C.double(y)) != 0
}

func shouldPressClose(clicked, screenMissing, closeEnabled bool) bool {
	return closeEnabled && !clicked && !screenMissing
}

func shouldScroll(clicked, closed bool) bool {
	return !clicked && !closed
}

func scrollPage(domain string) bool {
	cDomain := C.CString(domain)
	defer C.free(unsafe.Pointer(cDomain))
	return C.scroll_slowly(cDomain) != 0
}

// AX tries every configured close label (cheap); the OCR fallback uses the
// first one only, since a screen capture is needed for each attempt.
func pressClose(domain string, titles []string) (string, string) {
	for _, title := range titles {
		if axPressClose(title, domain) == 1 {
			return "accessibility", title
		}
	}
	if len(titles) == 0 {
		return "", ""
	}
	title := titles[0]
	x, y, r := ocrFindExact(title, domain)
	if r == 1 {
		if clickAt(x, y) {
			return "ocr", title
		}
		fmt.Fprintln(os.Stderr, "failed to create mouse click events.")
		return "", ""
	}
	if r == -2 {
		return "screen-recording-missing", ""
	}
	return "", ""
}

func axPressClose(title, domain string) int {
	cTitle := C.CString(title)
	defer C.free(unsafe.Pointer(cTitle))
	cDomain := C.CString(domain)
	defer C.free(unsafe.Pointer(cDomain))
	return int(C.ax_press_close_button(cTitle, cDomain))
}

func ocrFindExact(text, domain string) (float64, float64, int) {
	cText := C.CString(text)
	defer C.free(unsafe.Pointer(cText))
	cDomain := C.CString(domain)
	defer C.free(unsafe.Pointer(cDomain))
	var x, y C.double
	r := int(C.ocr_find_exact(cText, &x, &y, cDomain))
	return float64(x), float64(y), r
}

func axDebug(title, domain string) {
	c := C.CString(title)
	defer C.free(unsafe.Pointer(c))
	cDomain := C.CString(domain)
	defer C.free(unsafe.Pointer(cDomain))
	C.ax_dump(c, cDomain)
}

func ocrDebug(domain string) int {
	cDomain := C.CString(domain)
	defer C.free(unsafe.Pointer(cDomain))
	var x, y C.double
	return int(C.ocr_scan(nil, &x, &y, 1, cDomain, 0))
}

func urlMatchesDomain(rawURL, domain string) bool {
	cURL := C.CString(rawURL)
	defer C.free(unsafe.Pointer(cURL))
	cDomain := C.CString(domain)
	defer C.free(unsafe.Pointer(cDomain))
	return C.url_str_matches_domain(cURL, cDomain) == 1
}

func preventDisplaySleep() bool {
	return C.prevent_display_sleep() == 1
}

func allowDisplaySleep() {
	C.allow_display_sleep()
}
