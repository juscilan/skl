package main

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework ApplicationServices -framework CoreGraphics -framework CoreFoundation -framework AppKit -framework Foundation -framework Vision -framework ImageIO -framework IOKit
#import <ApplicationServices/ApplicationServices.h>
#import <CoreGraphics/CoreGraphics.h>
#import <AppKit/AppKit.h>
#import <Foundation/Foundation.h>
#import <IOKit/pwr_mgt/IOPMLib.h>
#import <Vision/Vision.h>
#include <math.h>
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

#define AX_MAX_NEEDLES 16

typedef struct {
	CFStringRef needle;
	AXUIElementRef exact;
	AXUIElementRef sub;
} AxNeedle;

// Walks the tree once looking for every needle at the same time. Exact matches
// are kept separately from substring matches so the caller can prefer exact
// ones globally (matching the old two-phase behavior with a single traversal).
static void ax_find_multi(AXUIElementRef el, AxNeedle *needles, int nneedles, int depth, int *budget) {
	if (!el || depth > 80 || *budget <= 0) return;
	(*budget)--;

	bool want_exact = false;
	for (int i = 0; i < nneedles; i++) {
		if (!needles[i].exact) { want_exact = true; break; }
	}
	if (!want_exact) return;

	CFStringRef attrs[] = {
		CFSTR("AXTitle"), CFSTR("AXDescription"), CFSTR("AXValue"),
		CFSTR("AXHelp"), CFSTR("AXIdentifier"), CFSTR("AXLabel")
	};
	int nattrs = (int)(sizeof(attrs) / sizeof(attrs[0]));
	CFTypeRef vals[6];
	for (int a = 0; a < nattrs; a++) vals[a] = NULL;
	for (int a = 0; a < nattrs; a++) {
		if (AXUIElementCopyAttributeValue(el, attrs[a], &vals[a]) != kAXErrorSuccess) vals[a] = NULL;
	}

	bool hit_exact[AX_MAX_NEEDLES] = {false};
	bool hit_sub[AX_MAX_NEEDLES] = {false};
	bool any_match = false;
	for (int i = 0; i < nneedles; i++) {
		if (needles[i].exact) continue;
		for (int a = 0; a < nattrs; a++) {
			CFTypeRef v = vals[a];
			if (!v || CFGetTypeID(v) != CFStringGetTypeID()) continue;
			if (cf_str_equals(v, needles[i].needle)) hit_exact[i] = true;
			else if (!needles[i].sub && cf_str_contains(v, needles[i].needle)) hit_sub[i] = true;
		}
		if (hit_exact[i] || hit_sub[i]) any_match = true;
	}
	if (any_match) {
		AXUIElementRef target = pressable_ancestor(el);
		if (target) {
			for (int i = 0; i < nneedles; i++) {
				if (hit_exact[i] && !needles[i].exact) {
					needles[i].exact = (AXUIElementRef)CFRetain(target);
				} else if (hit_sub[i] && !needles[i].sub && !needles[i].exact) {
					needles[i].sub = (AXUIElementRef)CFRetain(target);
				}
			}
			CFRelease(target);
		}
	}
	for (int a = 0; a < nattrs; a++) {
		if (vals[a]) CFRelease(vals[a]);
	}

	CFTypeRef children = NULL;
	if (AXUIElementCopyAttributeValue(el, kAXChildrenAttribute, &children) == kAXErrorSuccess && children) {
		if (CFGetTypeID(children) == CFArrayGetTypeID()) {
			CFArrayRef arr = (CFArrayRef)children;
			CFIndex n = CFArrayGetCount(arr);
			for (CFIndex i = 0; i < n; i++) {
				ax_find_multi((AXUIElementRef)CFArrayGetValueAtIndex(arr, i), needles, nneedles, depth + 1, budget);
			}
		}
		CFRelease(children);
	}
}

static void ax_find_dialog_multi(AXUIElementRef el, AxNeedle *needles, int nneedles, int depth, int *budget) {
	if (!el || depth > 3 || *budget <= 0) return;
	(*budget)--;

	if (depth > 0 && (ax_role_equals(el, CFSTR("AXSheet")) || ax_role_equals(el, CFSTR("AXDialog")))) {
		ax_find_multi(el, needles, nneedles, 0, budget);
		return;
	}

	CFTypeRef children = NULL;
	if (AXUIElementCopyAttributeValue(el, kAXChildrenAttribute, &children) == kAXErrorSuccess && children) {
		if (CFGetTypeID(children) == CFArrayGetTypeID()) {
			CFArrayRef arr = (CFArrayRef)children;
			CFIndex n = CFArrayGetCount(arr);
			for (CFIndex i = 0; i < n; i++) {
				ax_find_dialog_multi((AXUIElementRef)CFArrayGetValueAtIndex(arr, i), needles, nneedles, depth + 1, budget);
			}
		}
		CFRelease(children);
	}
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

// Searches every on-screen app (filtered by domain window when set) for any of
// the given labels and presses the best match: an exact match (in label order)
// is preferred, falling back to a substring match. Returns the 1-based index of
// the matched label, or 0 when nothing was found.
static int ax_press_multi(char **titles, int ntitles, const char *domain) {
	if (!titles || ntitles <= 0) return 0;
	if (ntitles > AX_MAX_NEEDLES) ntitles = AX_MAX_NEEDLES;

	AxNeedle needles[AX_MAX_NEEDLES];
	int created = 0;
	for (int i = 0; i < ntitles; i++) {
		needles[i].needle = CFStringCreateWithCString(NULL, titles[i], kCFStringEncodingUTF8);
		needles[i].exact = NULL;
		needles[i].sub = NULL;
		if (!needles[i].needle) break;
		created++;
	}
	if (created == 0) return 0;
	ntitles = created;

	bool hasDomain = (domain != NULL && domain[0] != '\0');
	pid_t pids[256];
	int n = window_pids(pids, 256);
	int chosen = -1;

	for (int i = 0; i < n && chosen < 0; i++) {
		AXUIElementRef app = AXUIElementCreateApplication(pids[i]);
		if (!app) continue;

		// Nudge Chromium/Electron apps to build their accessibility tree.
		AXUIElementSetAttributeValue(app, CFSTR("AXEnhancedUserInterface"), kCFBooleanTrue);
		AXUIElementSetAttributeValue(app, CFSTR("AXManualAccessibility"), kCFBooleanTrue);

		if (!hasDomain) {
			int budget = 40000;
			ax_find_multi(app, needles, ntitles, 0, &budget);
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
						int budget = 40000;
						for (int k = 0; k < nwa; k++) {
							ax_find_multi(webareas[k], needles, ntitles, 0, &budget);
						}
						ax_find_dialog_multi(win, needles, ntitles, 0, &budget);
						for (int k = 0; k < nwa; k++) CFRelease(webareas[k]);
					}
				}
				CFRelease(winsRef);
			}
		}
		CFRelease(app);

		// Stop as soon as an exact match was found anywhere.
		for (int j = 0; j < ntitles; j++) {
			if (needles[j].exact) { chosen = j; break; }
		}
	}

	if (chosen < 0) {
		for (int j = 0; j < ntitles; j++) {
			if (needles[j].sub) { chosen = j; break; }
		}
	}

	int result = 0;
	if (chosen >= 0) {
		AXUIElementRef target = needles[chosen].exact ? needles[chosen].exact : needles[chosen].sub;
		if (target && AXUIElementPerformAction(target, kAXPressAction) == kAXErrorSuccess) {
			result = chosen + 1;
		}
	}

	for (int j = 0; j < ntitles; j++) {
		if (needles[j].exact) CFRelease(needles[j].exact);
		if (needles[j].sub) CFRelease(needles[j].sub);
		CFRelease(needles[j].needle);
	}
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

		// First (topmost) normal window covering (x, y) must be a matching
		// domain window itself. Compare bounds as well as pid so a different
		// window of the same browser (on another site) cannot receive clicks
		// or scroll events when it overlaps a LinkedIn window.
		CFNumberRef pidNum = (CFNumberRef)CFDictionaryGetValue(info, kCGWindowOwnerPID);
		int pid = 0;
		CGRect topRect = CGRectZero;
		if (pidNum && CFNumberGetValue(pidNum, kCFNumberIntType, &pid) &&
		    CGRectMakeWithDictionaryRepresentation(b, &topRect)) {
			for (int k = 0; k < nrects; k++) {
				CGRect dr = rects[k].rect;
				if (rects[k].pid == pid &&
				    fabs(topRect.origin.x - dr.origin.x) <= 2.0 &&
				    fabs(topRect.origin.y - dr.origin.y) <= 2.0 &&
				    fabs(topRect.size.width - dr.size.width) <= 2.0 &&
				    fabs(topRect.size.height - dr.size.height) <= 2.0) {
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

static bool find_scroll_point(const DomainRect *rects, int nrects, CGPoint *out) {
	static const double fx[] = {0.5, 0.5, 0.5, 0.3, 0.7, 0.3, 0.7};
	static const double fy[] = {0.5, 0.3, 0.7, 0.5, 0.5, 0.3, 0.7};
	for (int r = 0; r < nrects; r++) {
		CGRect rect = rects[r].rect;
		for (int i = 0; i < 7; i++) {
			CGPoint p = CGPointMake(rect.origin.x + rect.size.width * fx[i],
			                        rect.origin.y + rect.size.height * fy[i]);
			if (point_in_visible_domain_window(p.x, p.y, rects, nrects)) {
				*out = p;
				return true;
			}
		}
	}
	return false;
}

// Slowly scrolls down only inside a visible window on the target domain.
// When a domain is specified, no mouse movement/scroll happens unless a
// visible point inside a matching domain window is found.
static int scroll_slowly(const char *domain) {
	DomainRect rects[64];
	int nrects = 0;
	bool hasDomain = (domain != NULL && domain[0] != '\0');
	if (hasDomain) {
		nrects = collect_domain_rects(domain, rects, 64);
		if (nrects <= 0) return 0;
	}

	CGRect target = CGDisplayBounds(CGMainDisplayID());
	if (nrects > 0) {
		target = rects[0].rect;
	}
	if (target.size.width <= 1.0 || target.size.height <= 1.0) return 0;

	CGPoint p = CGPointMake(target.origin.x + target.size.width * 0.5,
	                        target.origin.y + target.size.height * 0.6);
	if (hasDomain) {
		CGPoint domainPoint;
		if (!find_scroll_point(rects, nrects, &domainPoint)) return 0;
		p = domainPoint;
	}

	CGEventRef ev = CGEventCreate(NULL);
	if (!ev) return 0;
	CGPoint saved = CGEventGetLocation(ev);
	CFRelease(ev);

	CGWarpMouseCursorPosition(p);
	usleep(60000);

	for (int i = 0; i < 10; i++) {
		CGEventRef wheel = CGEventCreateScrollWheelEvent(NULL, kCGScrollEventUnitPixel, 1, -120);
		if (!wheel) {
			CGWarpMouseCursorPosition(saved);
			return 0;
		}
		CGEventSetIntegerValueField(wheel, kCGScrollWheelEventIsContinuous, 1);
		CGEventSetLocation(wheel, p);
		CGEventPost(kCGHIDEventTap, wheel);
		CFRelease(wheel);
		usleep(60000);
	}

	usleep(100000);
	CGWarpMouseCursorPosition(saved);
	return 1;
}

// Raises the AX window matching a previously collected domain window rect.
static void ax_raise_domain_window(pid_t pid, CGRect rect) {
	AXUIElementRef app = AXUIElementCreateApplication(pid);
	if (!app) return;
	CFTypeRef winsRef = NULL;
	if (AXUIElementCopyAttributeValue(app, kAXWindowsAttribute, &winsRef) == kAXErrorSuccess && winsRef) {
		if (CFGetTypeID(winsRef) == CFArrayGetTypeID()) {
			CFArrayRef wins = (CFArrayRef)winsRef;
			CFIndex nw = CFArrayGetCount(wins);
			for (CFIndex w = 0; w < nw; w++) {
				AXUIElementRef win = (AXUIElementRef)CFArrayGetValueAtIndex(wins, w);
				CGRect r;
				if (ax_get_rect(win, &r) &&
				    fabs(r.origin.x - rect.origin.x) <= 2.0 &&
				    fabs(r.origin.y - rect.origin.y) <= 2.0 &&
				    fabs(r.size.width - rect.size.width) <= 2.0 &&
				    fabs(r.size.height - rect.size.height) <= 2.0) {
					AXUIElementPerformAction(win, kAXRaiseAction);
					break;
				}
			}
		}
		CFRelease(winsRef);
	}
	CFRelease(app);
}

// Sends Command+Shift+R (hard reload, bypassing cache) to a visible browser
// window on the target domain. Returns 1 if the keystroke was posted, 0 otherwise.
static int hard_reload_domain(const char *domain) {
	DomainRect rects[64];
	int nrects = 0;
	if (domain != NULL && domain[0] != '\0') {
		nrects = collect_domain_rects(domain, rects, 64);
		if (nrects <= 0) return 0;
	}

	pid_t targetPid = nrects > 0 ? rects[0].pid : 0;
	if (targetPid == 0) {
		// No domain filter: pick the frontmost on-screen app other than the
		// terminal that launched us, so we never reload the terminal itself.
		pid_t owners[64];
		int nowners = ancestor_pids(owners, 64);
		pid_t pids[256];
		int npids = window_pids(pids, 256);
		for (int i = 0; i < npids; i++) {
			bool owned = false;
			for (int j = 0; j < nowners; j++) if (owners[j] == pids[i]) { owned = true; break; }
			if (!owned) { targetPid = pids[i]; break; }
		}
	}

	if (targetPid > 0) {
		@autoreleasepool {
			NSRunningApplication *app = [NSRunningApplication runningApplicationWithProcessIdentifier:targetPid];
			[app activateWithOptions:0];
		}
		if (nrects > 0) ax_raise_domain_window(targetPid, rects[0].rect);
		usleep(200000);
	}

	// Virtual keycode 15 is the R key; Command+Shift+R is Chrome/Safari hard reload.
	CGEventFlags flags = kCGEventFlagMaskCommand | kCGEventFlagMaskShift;
	CGEventRef down = CGEventCreateKeyboardEvent(NULL, (CGKeyCode)15, true);
	CGEventRef up = CGEventCreateKeyboardEvent(NULL, (CGKeyCode)15, false);
	if (!down || !up) {
		if (down) CFRelease(down);
		if (up) CFRelease(up);
		return 0;
	}
	CGEventSetFlags(down, flags);
	CGEventSetFlags(up, flags);
	CGEventPost(kCGHIDEventTap, down);
	usleep(30000);
	CGEventPost(kCGHIDEventTap, up);
	CFRelease(down);
	CFRelease(up);
	usleep(150000);
	return 1;
}

// Sites CSS-elide button labels (a long label can render as a truncated
// "...") so OCR can see a truncated form of the full text.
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

// A screen capture + Vision OCR pass is expensive (~1.5s), so the recognized
// strings are cached for the whole lookup cycle and reused for every label
// instead of capturing the screen once per label.
#define OCR_CACHE_MAX 512

static char *ocr_cache_text[OCR_CACHE_MAX];
static double ocr_cache_x[OCR_CACHE_MAX];
static double ocr_cache_y[OCR_CACHE_MAX];
static int ocr_cache_count = 0;
static int ocr_cache_state = 0; // 0 = not refreshed, 1 = ready, -1 = failed, -2 = no screen
static DomainRect ocr_cache_domain_rects[64];
static int ocr_cache_domain_nrects = 0;

static void ocr_reset_cache(void) {
	for (int i = 0; i < ocr_cache_count; i++) {
		free(ocr_cache_text[i]);
		ocr_cache_text[i] = NULL;
	}
	ocr_cache_count = 0;
	ocr_cache_state = 0;
	ocr_cache_domain_nrects = 0;
}

// Runs screencapture + Vision OCR once and fills the cache. Returns the state:
// 1 ready, -1 recognition failed, -2 no screen image/capture.
static int ocr_refresh_cache(const char *domain, int force) {
	ocr_reset_cache();
	bool hasDomain = (domain != NULL && domain[0] != '\0');
	if (hasDomain) {
		ocr_cache_domain_nrects = collect_domain_rects(domain, ocr_cache_domain_rects, 64);
		if (!force && ocr_cache_domain_nrects == 0) {
			ocr_cache_state = 1;
			return ocr_cache_state;
		}
	}

	@autoreleasepool {
		char path[256];
		snprintf(path, sizeof(path), "/tmp/sendclick-%d.png", (int)getpid());

		char cmd[512];
		snprintf(cmd, sizeof(cmd), "screencapture -x -m -o '%s' 2>/dev/null", path);
		if (system(cmd) != 0) {
			unlink(path);
			ocr_cache_state = -2;
			return ocr_cache_state;
		}

		CFURLRef url = CFURLCreateFromFileSystemRepresentation(
			NULL, (const UInt8 *)path, (CFIndex)strlen(path), false);
		CGImageSourceRef src = url ? CGImageSourceCreateWithURL(url, NULL) : NULL;
		CGImageRef img = src ? CGImageSourceCreateImageAtIndex(src, 0, NULL) : NULL;
		if (url) CFRelease(url);
		if (!img) {
			if (src) CFRelease(src);
			unlink(path);
			ocr_cache_state = -2;
			return ocr_cache_state;
		}

		CGRect bounds = CGDisplayBounds(CGMainDisplayID());

		VNImageRequestHandler *handler = [[VNImageRequestHandler alloc] initWithCGImage:img options:@{}];
		VNRecognizeTextRequest *req = [[VNRecognizeTextRequest alloc] init];
		[req setRecognitionLevel:VNRequestTextRecognitionLevelAccurate];
		[req setUsesLanguageCorrection:NO];

		NSError *err = nil;
		int state = 1;
		if (![handler performRequests:@[req] error:&err]) {
			state = -1;
		} else {
			for (VNRecognizedTextObservation *obs in [req results]) {
				if (ocr_cache_count >= OCR_CACHE_MAX) break;
				VNRecognizedText *top = [[obs topCandidates:1] firstObject];
				if (!top) continue;
				NSString *s = [top string];
				const char *utf8 = s ? [s UTF8String] : NULL;
				if (!utf8) continue;
				char *copy = strdup(utf8);
				if (!copy) continue;
				CGRect bb = [obs boundingBox];
				double nx = bb.origin.x + bb.size.width / 2.0;
				double ny = 1.0 - (bb.origin.y + bb.size.height / 2.0);
				ocr_cache_text[ocr_cache_count] = copy;
				ocr_cache_x[ocr_cache_count] = bounds.origin.x + nx * bounds.size.width;
				ocr_cache_y[ocr_cache_count] = bounds.origin.y + ny * bounds.size.height;
				ocr_cache_count++;
			}
		}

		[handler release];
		[req release];
		CGImageRelease(img);
		if (src) CFRelease(src);
		unlink(path);
		ocr_cache_state = state;
		return ocr_cache_state;
	}
}

// Returns: 1 found (x,y set), 0 not found, -1 failed, -2 no screen image.
// When dump is non-zero, prints every recognized string and screen point instead
// of searching, and returns 1 if the screen could be read. With exact set, only
// a whole recognized string equal to the needle matches (used for "X" buttons).
static int ocr_scan(const char *text, double *outX, double *outY, int dump, const char *domain, int exact) {
	bool hasDomain = (domain != NULL && domain[0] != '\0');
	if (dump) {
		ocr_refresh_cache(domain, 1);
	} else if (ocr_cache_state == 0) {
		ocr_refresh_cache(domain, 0);
	}
	if (ocr_cache_state == -2) return -2;
	if (ocr_cache_state == -1) return -1;
	if (!dump && hasDomain && ocr_cache_domain_nrects == 0) return 0;

	if (dump) {
		for (int i = 0; i < ocr_cache_count; i++) {
			double px = ocr_cache_x[i], py = ocr_cache_y[i];
			const char *tag = (hasDomain && point_in_visible_domain_window(px, py, ocr_cache_domain_rects, ocr_cache_domain_nrects)) ? " [domain]" : "";
			printf("OCR (%.0f,%.0f)%s \"%s\"\n", px, py, tag, ocr_cache_text[i]);
		}
		return 1;
	}
	if (!text) return 0;

	@autoreleasepool {
		NSString *needle = [NSString stringWithUTF8String:text];
		if (!needle) return 0;
		pid_t owners[64];
		int nowners = ancestor_pids(owners, 64);
		for (int i = 0; i < ocr_cache_count; i++) {
			NSString *s = [NSString stringWithUTF8String:ocr_cache_text[i]];
			if (!s) continue;
			if (ocr_text_matches(s, needle, exact)) {
				// Reject hits where the word is buried inside a long line (shell prompt,
				// command line, log output, status text). Real button labels are short.
				NSUInteger tl = [s length], nl = [needle length];
				double px = ocr_cache_x[i], py = ocr_cache_y[i];
				if (tl <= nl * 2 + 16 &&
				    !point_in_owned_window(px, py, owners, nowners) &&
				    (!hasDomain || point_in_visible_domain_window(px, py, ocr_cache_domain_rects, ocr_cache_domain_nrects))) {
					*outX = px;
					*outY = py;
					return 1;
				}
			}
		}
	}
	return 0;
}

static int ocr_find(const char *text, double *outX, double *outY, const char *domain) {
	return ocr_scan(text, outX, outY, 0, domain, 0);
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

var defaultTitles = []string{"Conectar", "Seguir"}

const defaultDomain = "linkedin.com"

const clickWait = 4 * time.Second

func loopWait(clicked bool, interval time.Duration) time.Duration {
	if clicked {
		return clickWait
	}
	return interval
}

// Reload only on an idle pass so a hard refresh never interrupts a click.
func shouldReload(now, lastReload time.Time, every time.Duration, clicked bool) bool {
	return every > 0 && !clicked && now.Sub(lastReload) >= every
}

func main() {
	delay := flag.Int("delay", 1, "seconds to wait before starting")
	interval := flag.Duration("interval", 500*time.Millisecond, "delay between clicks")
	titles := &titlesFlag{values: append([]string(nil), defaultTitles...)}
	flag.Var(titles, "title", "text/title of a button to click (repeatable; defaults: Conectar, Seguir)")
	domainFlag := flag.String("domain", defaultDomain, "only click and scroll inside browser windows on this domain (empty = any)")
	count := flag.Int("count", 0, "stop after N clicks (0 = run forever)")
	reloadEvery := flag.Duration("reload", 2*time.Minute, "periodically send Command+Shift+R to hard-reload the page (0 = off)")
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
	lastReload := time.Now()
	for {
		clickedThisPass := false
		scrolledThisPass := false
		reloadedThisPass := false
		screenMissing := false
		ocrReset()
		for _, res := range pressTargets(domain, titles.values) {
			switch res.method {
			case "accessibility", "ocr":
				clickedThisPass = true
				lastStatus = ""
				clicks++
				fmt.Printf("clicked %q via %s (#%d)\n", res.title, res.method, clicks)
				if *count > 0 && clicks >= *count {
					fmt.Printf("reached %d click(s), done.\n", clicks)
					return
				}
			case "screen-recording-missing":
				screenMissing = true
			}
		}

		now := time.Now()
		if shouldReload(now, lastReload, *reloadEvery, clickedThisPass) {
			lastReload = now
			if hardReload(domain) {
				reloadedThisPass = true
				lastStatus = "reloading"
				fmt.Println("sent Command+Shift+R (hard reload)...")
			}
		}

		if !reloadedThisPass && shouldScroll(clickedThisPass) && scrollPage(domain) {
			scrolledThisPass = true
			lastStatus = ""
		}

		switch {
		case clickedThisPass:
		case reloadedThisPass:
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
		case <-time.After(loopWait(clickedThisPass, *interval)):
		}
	}
}

type clickResult struct {
	method string
	title  string
}

// Looks for all target labels at once: one Accessibility pass for every label,
// then (if Accessibility found nothing) cached OCR results for each label.
func pressTargets(domain string, titles []string) []clickResult {
	var out []clickResult
	if len(titles) == 0 {
		return out
	}
	if idx := axPressAny(titles, domain); idx >= 0 {
		return append(out, clickResult{"accessibility", titles[idx]})
	}
	for _, title := range titles {
		x, y, r := ocrFind(title, domain)
		if r == 1 {
			if clickAt(x, y) {
				return append(out, clickResult{"ocr", title})
			}
			fmt.Fprintln(os.Stderr, "failed to create mouse click events.")
		} else if r == -2 {
			out = append(out, clickResult{"screen-recording-missing", ""})
			break
		}
	}
	return out
}

func axPressAny(titles []string, domain string) int {
	if len(titles) == 0 {
		return -1
	}
	cTitles := make([]*C.char, len(titles))
	for i, title := range titles {
		cTitles[i] = C.CString(title)
		defer C.free(unsafe.Pointer(cTitles[i]))
	}
	cDomain := C.CString(domain)
	defer C.free(unsafe.Pointer(cDomain))
	idx := int(C.ax_press_multi((**C.char)(unsafe.Pointer(&cTitles[0])), C.int(len(titles)), cDomain))
	if idx <= 0 {
		return -1
	}
	return idx - 1
}

func ocrReset() {
	C.ocr_reset_cache()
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

func shouldScroll(clicked bool) bool {
	return !clicked
}

func scrollPage(domain string) bool {
	cDomain := C.CString(domain)
	defer C.free(unsafe.Pointer(cDomain))
	return C.scroll_slowly(cDomain) != 0
}

func hardReload(domain string) bool {
	cDomain := C.CString(domain)
	defer C.free(unsafe.Pointer(cDomain))
	return C.hard_reload_domain(cDomain) != 0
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
