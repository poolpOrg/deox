#include "game_stdinc.h"
#define GAME_EVENT_KEY 0x300
#define GAME_EVENT_MOVE 0x400
typedef struct Game_KeyEvent { Game_Uint32 type; Game_Uint32 reserved; uint64_t timestamp; int32_t key; } Game_KeyEvent;
typedef struct Game_MoveEvent { Game_Uint32 type; float x, y; } Game_MoveEvent;
typedef union Game_Event { Game_Uint32 type; Game_KeyEvent key; Game_MoveEvent move; uint8_t padding[64]; } Game_Event;
typedef struct Game_Queued { int n; Game_Event ev; } Game_Queued;
typedef struct Game_Binding { int kind; union { int button; struct { int axis; int dir; } axis; } input; } Game_Binding;
int Game_PushKey(int32_t key);
int Game_PollEvent(Game_Event *ev);
Game_Event Game_Echo(Game_Event ev);
int Game_Bound(const Game_Binding *b);
