// LD_PRELOAD shim: times eglSwapBuffers so the harness can split Gio's
// synchronous e.Frame (gpu.Frame + Present on X11) into its two parts.
// Build: gcc -shared -fPIC -O2 -o bench/swapshim.so bench/swapshim.c -ldl
#define _GNU_SOURCE
#include <dlfcn.h>
#include <stdint.h>
#include <time.h>

typedef unsigned int (*swap_fn)(void *, void *);
volatile int64_t spike_swap_ns_total = 0;
volatile int64_t spike_swap_count = 0;

unsigned int eglSwapBuffers(void *dpy, void *surf) {
	static swap_fn real;
	if (!real) real = (swap_fn)dlsym(RTLD_NEXT, "eglSwapBuffers");
	struct timespec a, b;
	clock_gettime(CLOCK_MONOTONIC, &a);
	unsigned int r = real(dpy, surf);
	clock_gettime(CLOCK_MONOTONIC, &b);
	spike_swap_ns_total += (int64_t)(b.tv_sec - a.tv_sec) * 1000000000 + (b.tv_nsec - a.tv_nsec);
	spike_swap_count++;
	return r;
}
