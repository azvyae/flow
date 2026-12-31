#include <wayland-client.h>

struct flow_activation;
struct flow_activation *flow_activation_create(struct wl_display *, struct wl_surface *);
void flow_activation_destroy(struct flow_activation *);
void flow_activation_abandon(struct flow_activation *);
int flow_activation_request(struct flow_activation *);
int flow_activation_response(struct flow_activation *, const char **);
int flow_activation_activate(struct flow_activation *, const char *);
void flow_activation_cancel(struct flow_activation *);
