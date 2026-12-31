//go:build linux && cgo

// Gio 0.10.3 paces its frames on Wayland by itself and asks EGL not to wait
// for the display, but it asks before a context is current. EGL then refuses,
// eglSwapBuffers keeps waiting, and it waits for ever while nobody can see the
// window: the display is off, or another window covers this one. The whole
// interface hangs, Quit and the tray included.
//
// These two functions stand before the ones of libEGL. They keep an interval
// that was refused for lack of a context, and set it with the first context.

#define _GNU_SOURCE
#include <EGL/egl.h>
#include <dlfcn.h>
#include <pthread.h>

static EGLBoolean (*real_interval)(EGLDisplay, EGLint);
static EGLBoolean (*real_current)(EGLDisplay, EGLSurface, EGLSurface, EGLContext);
static pthread_once_t once = PTHREAD_ONCE_INIT;

// Not thread-local, which would need the dynamic loader as a library. Flow has
// one window, whose thread is the only one to ask.
static pthread_mutex_t lock = PTHREAD_MUTEX_INITIALIZER;
static EGLDisplay waiting;
static EGLint wanted;

static void find(void) {
	void *egl = dlopen("libEGL.so.1", RTLD_NOW | RTLD_LOCAL);
	if (egl == NULL)
		return;
	*(void **)&real_interval = dlsym(egl, "eglSwapInterval");
	*(void **)&real_current = dlsym(egl, "eglMakeCurrent");
}

EGLBoolean eglSwapInterval(EGLDisplay display, EGLint interval) {
	pthread_once(&once, find);
	if (real_interval == NULL)
		return EGL_FALSE;
	if (eglGetCurrentContext() == EGL_NO_CONTEXT) {
		pthread_mutex_lock(&lock);
		waiting = display;
		wanted = interval;
		pthread_mutex_unlock(&lock);
		return EGL_TRUE;
	}
	return real_interval(display, interval);
}

EGLBoolean eglMakeCurrent(EGLDisplay display, EGLSurface draw, EGLSurface read, EGLContext context) {
	pthread_once(&once, find);
	if (real_current == NULL)
		return EGL_FALSE;
	EGLBoolean ok = real_current(display, draw, read, context);
	if (ok && context != EGL_NO_CONTEXT && draw != EGL_NO_SURFACE) {
		pthread_mutex_lock(&lock);
		if (waiting != EGL_NO_DISPLAY && waiting == display) {
			real_interval(display, wanted);
			waiting = EGL_NO_DISPLAY;
		}
		pthread_mutex_unlock(&lock);
	}
	return ok;
}
