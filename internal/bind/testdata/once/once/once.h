/* An umbrella as GTK's gtk/gtk.h is: #pragma once, a macro its parts
 * check for, and a part that includes the umbrella again. */
#pragma once

#define ONCE_INSIDE

#include "once_a.h"
#include "once_b.h"

#undef ONCE_INSIDE
