/* What main.dx calls, linked with it. */
#include <string.h>
#include "game/game.h"

static Game_Event queue[8];
static int queued, head;

int Game_PushKey(int32_t key) {
	Game_Event e;
	memset(&e, 0, sizeof e);
	e.key.type = GAME_EVENT_KEY;
	e.key.key = key;
	queue[queued++] = e;
	return 1;
}

int Game_PollEvent(Game_Event *ev) {
	if (head == queued) return 0;
	*ev = queue[head++];
	return 1;
}

Game_Event Game_Echo(Game_Event ev) {
	ev.move.x *= 2;
	ev.move.y *= 2;
	return ev;
}

int Game_Bound(const Game_Binding *b) { return b->kind * 100 + b->input.button; }
