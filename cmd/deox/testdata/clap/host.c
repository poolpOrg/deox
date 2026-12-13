/* A CLAP host, as small as a test of examples/clap needs (docs/audio.md,
 * step 4), over CLAP's own headers, vendored in examples/clap/include
 * (CLAP 1.2.10, MIT). It asserts the sizes and offsets that
 * examples/clap/clap.dx asserts of its structs, against the headers'.
 *
 * It dlopens the plug-in, reads clap_entry, finds the gain through the
 * factory, reads its ports and its parameter, and runs blocks through
 * it on a thread of its own, as a host's audio thread does: one block
 * at the default gain, one with two parameter events inside it, and
 * one after a flush outside processing. It prints what it checked; any
 * difference is a line starting with "bad". */
#include <dlfcn.h>
#include <math.h>
#include <pthread.h>
#include <stdbool.h>
#include <stddef.h>
#include <stdint.h>
#include <stdio.h>
#include <string.h>

#include <clap/clap.h>

/* The figures examples/clap/clap.dx asserts with @size and @offset,
 * held to CLAP's own headers: a deox struct that disagrees with them
 * fails here or in the checker. */
_Static_assert(sizeof(clap_version_t) == 12, "version");
_Static_assert(sizeof(clap_plugin_entry_t) == 40 && offsetof(clap_plugin_entry_t, init) == 16 &&
	       offsetof(clap_plugin_entry_t, deinit) == 24 && offsetof(clap_plugin_entry_t, get_factory) == 32, "entry");
_Static_assert(sizeof(clap_plugin_descriptor_t) == 88 && offsetof(clap_plugin_descriptor_t, id) == 16 &&
	       offsetof(clap_plugin_descriptor_t, description) == 72 && offsetof(clap_plugin_descriptor_t, features) == 80, "descriptor");
_Static_assert(sizeof(clap_plugin_factory_t) == 24 && offsetof(clap_plugin_factory_t, create_plugin) == 16, "factory");
_Static_assert(sizeof(clap_plugin_t) == 96 && offsetof(clap_plugin_t, plugin_data) == 8 &&
	       offsetof(clap_plugin_t, activate) == 32 && offsetof(clap_plugin_t, process) == 72 &&
	       offsetof(clap_plugin_t, on_main_thread) == 88, "plugin");
_Static_assert(sizeof(clap_audio_buffer_t) == 32 && offsetof(clap_audio_buffer_t, channel_count) == 16 &&
	       offsetof(clap_audio_buffer_t, latency) == 20 && offsetof(clap_audio_buffer_t, constant_mask) == 24, "buffer");
_Static_assert(sizeof(clap_event_header_t) == 16 && offsetof(clap_event_header_t, time) == 4 &&
	       offsetof(clap_event_header_t, space_id) == 8 && offsetof(clap_event_header_t, type) == 10 &&
	       offsetof(clap_event_header_t, flags) == 12, "header");
_Static_assert(sizeof(clap_event_param_value_t) == 56 && offsetof(clap_event_param_value_t, param_id) == 16 &&
	       offsetof(clap_event_param_value_t, cookie) == 24 && offsetof(clap_event_param_value_t, note_id) == 32 &&
	       offsetof(clap_event_param_value_t, port_index) == 36 && offsetof(clap_event_param_value_t, channel) == 38 &&
	       offsetof(clap_event_param_value_t, key) == 40 && offsetof(clap_event_param_value_t, value) == 48, "param value");
_Static_assert(sizeof(clap_input_events_t) == 24 && offsetof(clap_input_events_t, get) == 16, "input events");
_Static_assert(sizeof(clap_process_t) == 64 && offsetof(clap_process_t, frames_count) == 8 &&
	       offsetof(clap_process_t, audio_inputs) == 24 && offsetof(clap_process_t, audio_outputs) == 32 &&
	       offsetof(clap_process_t, audio_inputs_count) == 40 && offsetof(clap_process_t, audio_outputs_count) == 44 &&
	       offsetof(clap_process_t, in_events) == 48 && offsetof(clap_process_t, out_events) == 56, "process");
_Static_assert(sizeof(clap_audio_port_info_t) == 288 && offsetof(clap_audio_port_info_t, name) == 4 &&
	       offsetof(clap_audio_port_info_t, flags) == 260 && offsetof(clap_audio_port_info_t, channel_count) == 264 &&
	       offsetof(clap_audio_port_info_t, port_type) == 272 && offsetof(clap_audio_port_info_t, in_place_pair) == 280, "port info");
_Static_assert(sizeof(clap_plugin_audio_ports_t) == 16, "ports");
_Static_assert(sizeof(clap_param_info_t) == 1320 && offsetof(clap_param_info_t, cookie) == 8 &&
	       offsetof(clap_param_info_t, name) == 16 && offsetof(clap_param_info_t, module) == 272 &&
	       offsetof(clap_param_info_t, min_value) == 1296 && offsetof(clap_param_info_t, max_value) == 1304 &&
	       offsetof(clap_param_info_t, default_value) == 1312, "param info");
_Static_assert(sizeof(clap_plugin_params_t) == 48 && offsetof(clap_plugin_params_t, flush) == 40, "params");
_Static_assert(CLAP_EVENT_PARAM_VALUE == 5 && CLAP_PROCESS_CONTINUE == 1 &&
	       CLAP_PROCESS_ERROR == 0 && CLAP_AUDIO_PORT_IS_MAIN == 1 && CLAP_PARAM_IS_AUTOMATABLE == 32, "constants");

enum { FRAMES = 64 };

/* A list of events, sorted by time. */
typedef struct {
	clap_event_param_value_t ev[4];
	uint32_t n;
} events;

static uint32_t ev_size(const clap_input_events_t *l) { return ((const events *)l->ctx)->n; }

static const clap_event_header_t *ev_get(const clap_input_events_t *l, uint32_t i) {
	const events *e = l->ctx;
	return i < e->n ? &e->ev[i].header : NULL;
}

static void set_gain(events *e, uint32_t time, double value) {
	clap_event_param_value_t *v = &e->ev[e->n++];
	memset(v, 0, sizeof *v);
	v->header.size = sizeof *v;
	v->header.time = time;
	v->header.space_id = CLAP_CORE_EVENT_SPACE_ID;
	v->header.type = CLAP_EVENT_PARAM_VALUE;
	v->param_id = 0;
	v->note_id = -1;
	v->port_index = v->channel = v->key = -1;
	v->value = value;
}

typedef struct {
	const clap_plugin_t *plugin;
	events *ev;
	float in[2][FRAMES], out[2][FRAMES];
	int32_t status;
} block;

/* One block, on the thread that calls it. */
static void *run_block(void *arg) {
	block *b = arg;
	float *ins[2] = { b->in[0], b->in[1] }, *outs[2] = { b->out[0], b->out[1] };
	clap_audio_buffer_t in = { ins, NULL, 2, 0, 0 }, out = { outs, NULL, 2, 0, 0 };
	clap_input_events_t list = { b->ev, ev_size, ev_get };
	clap_process_t p = { 0, FRAMES, NULL, &in, &out, 1, 1, &list, NULL };
	for (int c = 0; c < 2; c++)
		for (int i = 0; i < FRAMES; i++)
			b->in[c][i] = (c ? -0.5f : 0.5f), b->out[c][i] = 99.0f;
	b->status = b->plugin->process(b->plugin, &p);
	return NULL;
}

/* Runs a block on a new thread, as a host's audio thread would. */
static void on_audio_thread(block *b) {
	pthread_t t;
	if (pthread_create(&t, NULL, run_block, b) != 0 || pthread_join(t, NULL) != 0)
		printf("bad: no audio thread\n");
}

/* Whether channel 0 holds 0.5 * g and channel 1 -0.5 * g on [from, to). */
static bool scaled(const block *b, int from, int to, double g) {
	for (int i = from; i < to; i++)
		if (fabsf(b->out[0][i] - (float)(0.5 * g)) > 1e-6f || fabsf(b->out[1][i] - (float)(-0.5 * g)) > 1e-6f)
			return false;
	return true;
}

int main(int argc, char **argv) {
	if (argc != 2) {
		fprintf(stderr, "usage: host plugin.clap\n");
		return 2;
	}
	void *lib = dlopen(argv[1], RTLD_NOW | RTLD_LOCAL);
	if (!lib) {
		printf("bad: dlopen: %s\n", dlerror());
		return 1;
	}
	const clap_plugin_entry_t *entry = dlsym(lib, "clap_entry");
	if (!entry) {
		printf("bad: no clap_entry\n");
		return 1;
	}
	printf("clap %u.%u.%u\n", entry->clap_version.major, entry->clap_version.minor, entry->clap_version.revision);
	if (!entry->init(argv[1])) {
		printf("bad: init\n");
		return 1;
	}
	printf("no other factory=%d\n", entry->get_factory("clap.preset-discovery-factory") == NULL);
	const clap_plugin_factory_t *f = entry->get_factory(CLAP_PLUGIN_FACTORY_ID);
	if (!f) {
		printf("bad: no factory\n");
		return 1;
	}
	const clap_plugin_descriptor_t *d = f->get_plugin_descriptor(f, 0);
	printf("plugins=%u id=%s name=%s feature=%s end=%d\n", f->get_plugin_count(f), d->id, d->name,
	       d->features[0], d->features[1] == NULL);
	clap_host_t host = { CLAP_VERSION_INIT, NULL, "test", "deox", "", "0", NULL, NULL, NULL, NULL };
	printf("unknown id refused=%d\n", f->create_plugin(f, &host, "org.example.nothing") == NULL);
	const clap_plugin_t *p = f->create_plugin(f, &host, d->id);
	if (!p || !p->init(p)) {
		printf("bad: create or init\n");
		return 1;
	}
	printf("same descriptor=%d\n", p->desc == d);

	const clap_plugin_audio_ports_t *ports = p->get_extension(p, CLAP_EXT_AUDIO_PORTS);
	clap_audio_port_info_t port;
	if (ports && ports->get(p, 0, true, &port))
		printf("ports in=%u out=%u name=%s channels=%u type=%s main=%u\n", ports->count(p, true), ports->count(p, false),
		       port.name, port.channel_count, port.port_type, port.flags & CLAP_AUDIO_PORT_IS_MAIN);
	const clap_plugin_params_t *params = p->get_extension(p, CLAP_EXT_PARAMS);
	clap_param_info_t info;
	if (params && params->get_info(p, 0, &info))
		printf("params=%u name=%s range=%g..%g default=%g\n", params->count(p), info.name, info.min_value,
		       info.max_value, info.default_value);
	printf("no other extension=%d\n", p->get_extension(p, CLAP_EXT_NOTE_PORTS) == NULL);

	if (!p->activate(p, 48000.0, 1, FRAMES) || !p->start_processing(p)) {
		printf("bad: activate\n");
		return 1;
	}
	static block b;
	static events none, two;
	b.plugin = p;
	b.ev = &none;
	on_audio_thread(&b);
	printf("unity status=%d ok=%d\n", b.status, scaled(&b, 0, FRAMES, 1.0));

	set_gain(&two, 16, 0.25);
	set_gain(&two, 40, 1.5);
	b.ev = &two;
	on_audio_thread(&b);
	printf("events status=%d ok=%d\n", b.status,
	       scaled(&b, 0, 16, 1.0) && scaled(&b, 16, 40, 0.25) && scaled(&b, 40, FRAMES, 1.5));
	p->stop_processing(p);

	/* Outside processing, a flush sets the gain; above 2 it is held to 2. */
	events late = { 0 };
	set_gain(&late, 0, 7.0);
	clap_input_events_t list = { &late, ev_size, ev_get };
	params->flush(p, &list, NULL);
	double v = 0;
	params->get_value(p, 0, &v);
	char text[32];
	double back = 0;
	bool texts = params->value_to_text(p, 0, 0.5, text, sizeof text) && params->text_to_value(p, 0, text, &back);
	printf("flushed=%g text=%s back=%g ok=%d\n", v, text, back, texts);
	p->start_processing(p);
	b.ev = &none;
	on_audio_thread(&b);
	printf("held status=%d ok=%d\n", b.status, scaled(&b, 0, FRAMES, 2.0));

	p->stop_processing(p);
	p->deactivate(p);
	p->destroy(p);
	entry->deinit();
	printf("done\n");
	return 0;
}
