#include <stdbool.h>
#include <sys/types.h>

enum { AX_OK = 0, AX_NOT_FOUND = 1, AX_FAILED = 2 };

bool ax_trusted(void);

// ax_dump returns every element of the app's windows as records of role,
// name, value and enabled, each field ended by \x1f and each record by \x1e.
// The caller frees the result. NULL means the app answered nothing.
char *ax_dump(pid_t pid);

int ax_press(pid_t pid, const char *role, const char *name);
int ax_write(pid_t pid, const char *role, const char *name, const char *text);

// ax_menu presses item in the app's menu-bar menu at index.
int ax_menu(pid_t pid, int index, const char *prefix);

// ax_window returns the CGWindowID of the app's largest window, or 0.
unsigned ax_window(pid_t pid);

// ax_raise makes pid the active app, switching to the Space its window is on.
void ax_raise(pid_t pid);
