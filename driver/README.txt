FRAME ICON FIX: SteamVR driver version (experimental test)

The driver only starts Frame Icon Fix when SteamVR starts. The icon work runs
as a separate program, which closes when SteamVR closes.

INSTALL
1. In the normal app, turn off Start with Windows, then Quit it.
2. Close SteamVR.
3. Extract this whole zip, then run: 1 Install driver.cmd
4. Start a stream as usual.

REMOVE
Close SteamVR, then run: 2 Remove driver.cmd

IF STEAMVR WON'T START
SteamVR may block add-ons after a crash. In SteamVR's settings, look under
Startup / Shutdown, Manage Add-ons, and turn frameiconfix off.
To switch the driver off by hand, make an empty file called off.txt in:
%LOCALAPPDATA%\FrameIconFix\driver\frameiconfix\bin\win64
