// The SteamVR driver version of Frame Icon Fix.
//
// This file is all that runs inside SteamVR (vrserver.exe). It adds no devices
// and does one thing: when SteamVR loads it, it starts FrameIconFix.exe as a
// separate program. Everything that could go wrong happens in that program,
// where a crash can't reach SteamVR.
//
// Kept safe by design:
//  - Init always reports success, so a failure here never stops SteamVR.
//  - Init returns at once. The program is started from a short-lived thread, so
//    a slow disk or virus scan can't hold SteamVR up.
//  - The per-frame function is empty.
//  - No memory is allocated, and there are no C++ exceptions or libraries.
//  - Faults while starting the program are caught and dropped.
//  - The program is started once per session and never restarted in a loop.

typedef unsigned short wchar;
typedef unsigned int u32;
typedef unsigned long long u64;
typedef void *handle;

typedef struct {
	u32 size;
	wchar *reserved, *desktop, *title;
	u32 x, y, width, height, columns, rows, fill, flags;
	unsigned short show, reserved2;
	void *reserved3;
	handle in, out, err;
} StartupInfo;

typedef struct {
	handle process, thread;
	u32 processId, threadId;
} ProcessInfo;

_Static_assert(sizeof(StartupInfo) == 104, "STARTUPINFOW layout");
_Static_assert(sizeof(ProcessInfo) == 24, "PROCESS_INFORMATION layout");

#define API __declspec(dllimport)
API int GetModuleHandleExW(u32 flags, const wchar *address, handle *module);
API u32 GetModuleFileNameW(handle module, wchar *path, u32 size);
API u32 GetFileAttributesW(const wchar *path);
API u32 GetCurrentProcessId(void);
API int CreateProcessW(const wchar *app, wchar *command, void *a, void *b, int inherit, u32 flags,
                       void *environment, const wchar *folder, StartupInfo *si, ProcessInfo *pi);
API handle CreateThread(void *security, u64 stack, u32 (*start)(void *), void *arg, u32 flags, u32 *id);
API int CloseHandle(handle h);

#define MAX_PATH_CHARS 2048
#define NO_FILE 0xffffffffu

// Fixed storage, so nothing is allocated and the stack stays small.
static wchar folder[MAX_PATH_CHARS], program[MAX_PATH_CHARS], marker[MAX_PATH_CHARS], command[MAX_PATH_CHARS + 64];
static StartupInfo startup;
static ProcessInfo process;
static volatile long started;

// Appends text if it fits. Returns the new length, or 0 if it doesn't fit.
static u32 append(wchar *to, u32 at, u32 max, const wchar *text) {
	if (!at && to != command) return 0;
	for (; *text; text++) {
		if (at + 1 >= max) return 0;
		to[at++] = *text;
	}
	to[at] = 0;
	return at;
}

__declspec(noinline) static void launch(void) {
	handle self = 0;
	// 4 = find by address, 1 = keep this DLL loaded, so it can't vanish under this thread
	if (!GetModuleHandleExW(4 | 1, (const wchar *)&started, &self)) return;
	u32 n = GetModuleFileNameW(self, folder, MAX_PATH_CHARS);
	if (!n || n >= MAX_PATH_CHARS) return;
	while (n && folder[n - 1] != '\\') n--;
	if (!n) return;
	folder[n] = 0;
	for (u32 i = 0; i <= n; i++) program[i] = marker[i] = folder[i];

	// A file called off.txt next to the DLL switches the driver off.
	if (!append(marker, n, MAX_PATH_CHARS, (const wchar *)L"off.txt")) return;
	if (GetFileAttributesW(marker) != NO_FILE) return;
	if (!append(program, n, MAX_PATH_CHARS, (const wchar *)L"FrameIconFix.exe")) return;
	if (GetFileAttributesW(program) == NO_FILE) return;

	wchar digits[12];
	u32 pid = GetCurrentProcessId(), d = 11;
	digits[d] = 0;
	do digits[--d] = (wchar)('0' + pid % 10); while (pid /= 10);

	const u32 max = MAX_PATH_CHARS + 64;
	u32 at = append(command, 0, max, (const wchar *)L"\"");
	at = at ? append(command, at, max, program) : 0;
	at = at ? append(command, at, max, (const wchar *)L"\" --steamvr ") : 0;
	at = at ? append(command, at, max, digits + d) : 0;
	if (!at) return;

	startup.size = sizeof startup;
	startup.flags = 0x80; // no "busy" mouse pointer
	// 0x4000 = below normal priority, so it never competes with the stream
	if (CreateProcessW(program, command, 0, 0, 0, 0x4000, 0, folder, &startup, &process)) {
		CloseHandle(process.thread);
		CloseHandle(process.process);
	}
}

static u32 starter(void *unused) {
	(void)unused;
	__try {
		launch();
	} __except (1) {
	}
	return 0;
}

// IServerTrackedDeviceProvider_004, as SteamVR sees it: a pointer to a table of
// functions, each taking the object as its first argument.

static u32 Init(void *self, void *context) {
	(void)self;
	(void)context;
	if (!__sync_lock_test_and_set(&started, 1)) {
		handle t = CreateThread(0, 0, starter, 0, 0, 0);
		if (t) CloseHandle(t);
	}
	return 0; // always success
}

static void Nothing(void *self) { (void)self; }

static const char *const versions[] = {"ITrackedDeviceServerDriver_005", "IServerTrackedDeviceProvider_004", 0};
static const char *const *GetInterfaceVersions(void *self) { (void)self; return versions; }
static unsigned char ShouldBlockStandbyMode(void *self) { (void)self; return 0; }

static const struct {
	u32 (*Init)(void *, void *);
	void (*Cleanup)(void *);
	const char *const *(*GetInterfaceVersions)(void *);
	void (*RunFrame)(void *);
	unsigned char (*ShouldBlockStandbyMode)(void *);
	void (*EnterStandby)(void *);
	void (*LeaveStandby)(void *);
} table = {Init, Nothing, GetInterfaceVersions, Nothing, ShouldBlockStandbyMode, Nothing, Nothing};

static const void *const provider = &table;

__declspec(dllexport) void *HmdDriverFactory(const char *name, int *result) {
	const char *want = versions[1];
	if (name) {
		while (*want && *name == *want) name++, want++;
		if (!*want && !*name) {
			if (result) *result = 0;
			return (void *)&provider;
		}
	}
	if (result) *result = 105; // VRInitError_Init_InterfaceNotFound
	return 0;
}
