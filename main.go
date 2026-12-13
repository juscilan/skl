package main

/*
#cgo LDFLAGS: -framework CoreGraphics -framework CoreFoundation -framework ApplicationServices
#include <ApplicationServices/ApplicationServices.h>
*/
import "C"

import (
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func main() {
	delay := flag.Int("delay", 5, "seconds to wait before the first click (position your cursor)")
	interval := flag.Duration("interval", 5*time.Second, "time between clicks")
	flag.Parse()

	if C.AXIsProcessTrusted() == 0 {
		fmt.Fprintln(os.Stderr, "warning: this app needs Accessibility permission to send clicks.")
		fmt.Fprintln(os.Stderr, "grant it under System Settings > Privacy & Security > Accessibility.")
	}

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)

	fmt.Printf("Move the cursor over the button you want to click.\n")
	fmt.Printf("First click in %d seconds, then every %s. Press Ctrl+C to stop.\n", *delay, *interval)

	for i := *delay; i > 0; i-- {
		fmt.Printf("  %d...\n", i)
		select {
		case <-stop:
			fmt.Println("stopped before the first click.")
			return
		case <-time.After(time.Second):
		}
	}

	loc := currentCursorPosition()
	fmt.Printf("Clicking at (%.0f, %.0f) in a loop.\n", float64(loc.x), float64(loc.y))

	clicks := 0
	for {
		click(loc)
		clicks++
		fmt.Printf("click #%d at (%.0f, %.0f)\n", clicks, float64(loc.x), float64(loc.y))

		select {
		case <-stop:
			fmt.Printf("\nstopped after %d click(s).\n", clicks)
			return
		case <-time.After(*interval):
		}
	}
}

func click(loc C.CGPoint) {
	postMouseEvent(C.kCGEventLeftMouseDown, loc)
	time.Sleep(50 * time.Millisecond)
	postMouseEvent(C.kCGEventLeftMouseUp, loc)
}

func currentCursorPosition() C.CGPoint {
	event := C.CGEventCreate(0)
	if event == 0 {
		fmt.Fprintln(os.Stderr, "error: could not read the cursor position")
		os.Exit(1)
	}
	defer C.CFRelease(C.CFTypeRef(event))

	return C.CGEventGetLocation(event)
}

func postMouseEvent(kind C.CGEventType, loc C.CGPoint) {
	event := C.CGEventCreateMouseEvent(0, kind, loc, C.kCGMouseButtonLeft)
	if event == 0 {
		fmt.Fprintln(os.Stderr, "error: could not create the mouse event")
		os.Exit(1)
	}
	defer C.CFRelease(C.CFTypeRef(event))

	// Force a single click so rapid repeats are not merged into a double-click.
	C.CGEventSetIntegerValueField(event, C.kCGMouseEventClickState, 1)

	C.CGEventPost(C.kCGHIDEventTap, event)
}
