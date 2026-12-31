//go:build !nowayland

#include "activation_linux.h"
#include "activation_protocol_linux.h"

#include <stdlib.h>
#include <string.h>
#include <unistd.h>

struct activation_seat {
    struct flow_activation *owner;
    struct activation_seat *next;
    struct wl_seat *seat;
    struct wl_pointer *pointer;
    struct wl_keyboard *keyboard;
    struct wl_surface *pointer_focus, *keyboard_focus;
    uint32_t name;
};

struct flow_activation {
    struct wl_display *display;
    struct wl_surface *surface;
    struct wl_event_queue *queue;
    struct wl_registry *registry;
    struct xdg_activation_v1 *protocol;
    struct xdg_activation_token_v1 *request;
    struct activation_seat *seats, *last_seat;
    uint32_t serial, protocol_name;
    int received;
    char *token;
};

static void remember_press(struct activation_seat *seat, uint32_t serial) {
    seat->owner->last_seat = seat;
    seat->owner->serial = serial;
}

static void pointer_enter(void *data, struct wl_pointer *pointer, uint32_t serial,
                          struct wl_surface *surface, wl_fixed_t x, wl_fixed_t y) {
    ((struct activation_seat *)data)->pointer_focus = surface;
}

static void pointer_leave(void *data, struct wl_pointer *pointer, uint32_t serial,
                          struct wl_surface *surface) {
    ((struct activation_seat *)data)->pointer_focus = NULL;
}

static void pointer_motion(void *data, struct wl_pointer *pointer, uint32_t time,
                           wl_fixed_t x, wl_fixed_t y) {}

static void pointer_button(void *data, struct wl_pointer *pointer, uint32_t serial,
                           uint32_t time, uint32_t button, uint32_t state) {
    struct activation_seat *seat = data;
    if (state == WL_POINTER_BUTTON_STATE_PRESSED && seat->pointer_focus == seat->owner->surface)
        remember_press(seat, serial);
}

static void pointer_axis(void *data, struct wl_pointer *pointer, uint32_t time,
                         uint32_t axis, wl_fixed_t value) {}

static const struct wl_pointer_listener pointer_listener = {
    .enter = pointer_enter, .leave = pointer_leave, .motion = pointer_motion,
    .button = pointer_button, .axis = pointer_axis,
};

static void keyboard_keymap(void *data, struct wl_keyboard *keyboard, uint32_t format,
                            int fd, uint32_t size) {
    close(fd);
}

static void keyboard_enter(void *data, struct wl_keyboard *keyboard, uint32_t serial,
                           struct wl_surface *surface, struct wl_array *keys) {
    ((struct activation_seat *)data)->keyboard_focus = surface;
}

static void keyboard_leave(void *data, struct wl_keyboard *keyboard, uint32_t serial,
                           struct wl_surface *surface) {
    ((struct activation_seat *)data)->keyboard_focus = NULL;
}

static void keyboard_key(void *data, struct wl_keyboard *keyboard, uint32_t serial,
                         uint32_t time, uint32_t key, uint32_t state) {
    struct activation_seat *seat = data;
    if (state == WL_KEYBOARD_KEY_STATE_PRESSED && seat->keyboard_focus == seat->owner->surface)
        remember_press(seat, serial);
}

static void keyboard_modifiers(void *data, struct wl_keyboard *keyboard, uint32_t serial,
                               uint32_t depressed, uint32_t latched, uint32_t locked, uint32_t group) {}

static const struct wl_keyboard_listener keyboard_listener = {
    .keymap = keyboard_keymap, .enter = keyboard_enter, .leave = keyboard_leave,
    .key = keyboard_key, .modifiers = keyboard_modifiers,
};

static void drop_pointer(struct activation_seat *seat) {
    if (!seat->pointer)
        return;
    if (wl_pointer_get_version(seat->pointer) >= WL_POINTER_RELEASE_SINCE_VERSION)
        wl_pointer_release(seat->pointer);
    else
        wl_pointer_destroy(seat->pointer);
    seat->pointer = NULL;
    seat->pointer_focus = NULL;
}

static void drop_keyboard(struct activation_seat *seat) {
    if (!seat->keyboard)
        return;
    if (wl_keyboard_get_version(seat->keyboard) >= WL_KEYBOARD_RELEASE_SINCE_VERSION)
        wl_keyboard_release(seat->keyboard);
    else
        wl_keyboard_destroy(seat->keyboard);
    seat->keyboard = NULL;
    seat->keyboard_focus = NULL;
}

static void seat_capabilities(void *data, struct wl_seat *proxy, uint32_t caps) {
    struct activation_seat *seat = data;
    if (caps & WL_SEAT_CAPABILITY_POINTER) {
        if (!seat->pointer) {
            seat->pointer = wl_seat_get_pointer(proxy);
            if (seat->pointer)
                wl_pointer_add_listener(seat->pointer, &pointer_listener, seat);
        }
    } else {
        drop_pointer(seat);
    }
    if (caps & WL_SEAT_CAPABILITY_KEYBOARD) {
        if (!seat->keyboard) {
            seat->keyboard = wl_seat_get_keyboard(proxy);
            if (seat->keyboard)
                wl_keyboard_add_listener(seat->keyboard, &keyboard_listener, seat);
        }
    } else {
        drop_keyboard(seat);
    }
}

static void seat_name(void *data, struct wl_seat *seat, const char *name) {}

static const struct wl_seat_listener seat_listener = {
    .capabilities = seat_capabilities, .name = seat_name,
};

static void drop_seat(struct flow_activation *a, struct activation_seat **link) {
    struct activation_seat *seat = *link;
    *link = seat->next;
    if (a->last_seat == seat)
        a->last_seat = NULL;
    drop_pointer(seat);
    drop_keyboard(seat);
    wl_seat_destroy(seat->seat);
    free(seat);
}

static void registry_global(void *data, struct wl_registry *registry, uint32_t name,
                            const char *interface, uint32_t version) {
    struct flow_activation *a = data;
    if (!strcmp(interface, xdg_activation_v1_interface.name) && !a->protocol) {
        a->protocol = wl_registry_bind(registry, name, &xdg_activation_v1_interface, 1);
        a->protocol_name = name;
    }
    if (strcmp(interface, wl_seat_interface.name))
        return;
    struct activation_seat *seat = calloc(1, sizeof(*seat));
    if (!seat)
        return;
    // v3 provides release requests for the input objects without adding new events.
    seat->seat = wl_registry_bind(registry, name, &wl_seat_interface, version < 3 ? version : 3);
    if (!seat->seat) {
        free(seat);
        return;
    }
    seat->name = name;
    seat->owner = a;
    seat->next = a->seats;
    a->seats = seat;
    wl_seat_add_listener(seat->seat, &seat_listener, seat);
}

static void registry_remove(void *data, struct wl_registry *registry, uint32_t name) {
    struct flow_activation *a = data;
    if (a->protocol && a->protocol_name == name) {
        xdg_activation_v1_destroy(a->protocol);
        a->protocol = NULL;
    }
    for (struct activation_seat **link = &a->seats; *link; link = &(*link)->next) {
        if ((*link)->name == name) {
            drop_seat(a, link);
            break;
        }
    }
}

static const struct wl_registry_listener registry_listener = {
    .global = registry_global, .global_remove = registry_remove,
};

static void token_done(void *data, struct xdg_activation_token_v1 *request, const char *token) {
    struct flow_activation *a = data;
    a->token = strdup(token);
    a->received = 1;
    xdg_activation_token_v1_destroy(request);
    a->request = NULL;
}

static const struct xdg_activation_token_v1_listener token_listener = { .done = token_done };

void flow_activation_cancel(struct flow_activation *a) {
    if (a->request)
        xdg_activation_token_v1_destroy(a->request);
    a->request = NULL;
    a->received = 0;
    free(a->token);
    a->token = NULL;
}

int flow_activation_request(struct flow_activation *a) {
    if (!a->protocol || !a->last_seat)
        return 0;
    struct xdg_activation_v1 *wrapper = wl_proxy_create_wrapper(a->protocol);
    if (!wrapper)
        return 0;
    wl_proxy_set_queue((struct wl_proxy *)wrapper, a->queue);
    a->request = xdg_activation_v1_get_activation_token(wrapper);
    wl_proxy_wrapper_destroy(wrapper);
    if (!a->request)
        return 0;
    xdg_activation_token_v1_add_listener(a->request, &token_listener, a);
    xdg_activation_token_v1_set_serial(a->request, a->serial, a->last_seat->seat);
    xdg_activation_token_v1_set_surface(a->request, a->surface);
    xdg_activation_token_v1_commit(a->request);
    return 1;
}

int flow_activation_activate(struct flow_activation *a, const char *token) {
    if (!a->protocol)
        return 0;
    xdg_activation_v1_activate(a->protocol, token, a->surface);
    wl_display_flush(a->display);
    return 1;
}

int flow_activation_response(struct flow_activation *a, const char **token) {
    if (wl_display_dispatch_queue_pending(a->display, a->queue) < 0)
        return -1;
    *token = a->token;
    return a->received;
}

void flow_activation_destroy(struct flow_activation *a) {
    flow_activation_cancel(a);
    while (a->seats)
        drop_seat(a, &a->seats);
    if (a->protocol)
        xdg_activation_v1_destroy(a->protocol);
    if (a->registry)
        wl_registry_destroy(a->registry);
    if (a->queue)
        wl_event_queue_destroy(a->queue);
    free(a);
}

struct flow_activation *flow_activation_create(struct wl_display *display, struct wl_surface *surface) {
    struct flow_activation *a = calloc(1, sizeof(*a));
    if (!a)
        return NULL;
    a->display = display;
    a->surface = surface;
    a->queue = wl_display_create_queue(display);
    // Gio dispatches input on the default queue, including motion when
    // there is no frame pending. Only token replies use the private queue.
    if (a->queue)
        a->registry = wl_display_get_registry(display);
    if (!a->registry) {
        flow_activation_destroy(a);
        return NULL;
    }
    wl_registry_add_listener(a->registry, &registry_listener, a);
    return a;
}

// Gio has already disconnected on fatal display errors. Its window cannot be
// recreated after that error, and no Wayland object can be accessed here.
void flow_activation_abandon(struct flow_activation *a) {
    while (a->seats) {
        struct activation_seat *seat = a->seats;
        a->seats = seat->next;
        free(seat);
    }
    free(a->token);
    free(a);
}
