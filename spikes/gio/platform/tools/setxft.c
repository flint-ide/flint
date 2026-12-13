// setxft DPI: sets RESOURCE_MANAGER on the root window (what xrdb does), for testing Gio's Xft.dpi scaling.
#include <X11/Xlib.h>
#include <X11/Xatom.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
int main(int argc, char **argv) {
	Display *d = XOpenDisplay(NULL);
	if (!d) return 1;
	char buf[64];
	snprintf(buf, sizeof buf, "Xft.dpi:\t%s\n", argv[1]);
	XChangeProperty(d, DefaultRootWindow(d), XA_RESOURCE_MANAGER, XA_STRING, 8, PropModeReplace, (unsigned char *)buf, strlen(buf));
	XSync(d, False);
	XCloseDisplay(d);
	return 0;
}
