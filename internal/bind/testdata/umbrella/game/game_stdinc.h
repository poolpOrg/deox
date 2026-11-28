#include <stdint.h>
#define GAME_UINT64_C(c) c##ULL
typedef uint32_t Game_Uint32;
#define GAME_INIT_VIDEO 0x00000020u
#define GAME_INIT_AUDIO ((Game_Uint32)0x10u)
#define GAME_INIT_ALL (GAME_INIT_VIDEO | GAME_INIT_AUDIO)
#define GAME_WINDOW_RESIZABLE GAME_UINT64_C(0x0000000000000020)
#define GAME_WINDOW_HIGH (GAME_UINT64_C(1) << 40)
#define GAME_NOT_A_NUMBER (sizeof(int) * 2)
