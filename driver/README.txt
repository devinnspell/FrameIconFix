FRAME ICON FIX: SteamVR driver version (experimental test)

Starts Frame Icon Fix with SteamVR and closes it when SteamVR closes.

INSTALL
1. On the headset, open Settings, then System, and turn on Developer Mode.
   On the new Developer page, choose Set User Password.
2. If you use the normal app, turn off Start with Windows in it, then Quit it.
3. Close SteamVR.
4. Extract this whole zip, then run: 1 Install driver.cmd
5. If the app opens, choose Set up headset and follow its steps.
   Close its window when you're done.
6. Start a stream as usual.

REMOVE
Close SteamVR, then run: 2 Remove driver.cmd

IF STEAMVR HAS TROUBLE
In SteamVR's settings, look under Startup / Shutdown, Manage Add-ons, and
turn frameiconfix off. SteamVR may also block it by itself after a crash.
To switch it off by hand, make an empty file called off.txt in:
%LOCALAPPDATA%\FrameIconFix\driver\frameiconfix\bin\win64

Security notes and source code:
https://github.com/devinnspell/FrameIconFix/tree/driver-test
