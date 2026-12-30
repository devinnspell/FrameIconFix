<img src="icon.png" alt="" width="96">

# Frame Icon Fix

A temporary fix for the "?" icons that PC overlay apps show in the Steam Frame dashboard while you stream from a PC. See [ValveSoftware/openvr issue #1942](https://github.com/ValveSoftware/openvr/issues/1942).

It's a small Windows app that runs on the PC you stream from and gives the headset each program's own icon. It has been used with fpsVR and OVR Advanced Settings on one Steam Frame, so expect rough edges.

This is an unofficial community tool. It isn't made or endorsed by Valve, and it was written with the help of an AI assistant.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/window-dark.png">
  <img src="docs/window-light.png" alt="The app window: four overlay apps listed with their icons, and a Start with Windows option" width="480">
</picture>

*The app's window, shown with sample apps.*

> **This is the experimental SteamVR driver version.** It starts with SteamVR and closes with it, so nothing runs in between. It has only been used on one PC so far. For the regular app, see the [main branch](https://github.com/devinnspell/FrameIconFix/tree/main).

## What you need

- A 64-bit Windows PC with SteamVR and the Windows OpenSSH Client
- A Steam Frame on the same network as the PC

## Set up

1. On the headset, open **Settings > System** and turn on **Developer Mode**. On the **Developer** page that appears, choose **Set User Password**.
2. If you already use the regular app, turn off **Start with Windows** in it and choose **Quit**.
3. Download `FrameIconFix_driver_test.zip` from the newest "SteamVR driver test" on the [Releases page](https://github.com/devinnspell/FrameIconFix/releases), and extract the whole zip.
4. Close SteamVR, then run **1 Install driver**. You can delete the extracted folder afterwards, but keep the zip in case you want to remove the driver later.
5. If this PC hasn't been set up with your headset yet, the app opens. Choose **Set up headset**. A console window asks for the headset password once, and the first time it also asks whether to trust the headset. Restart the headset if the app asks you to, then close the app's window.
6. Start a stream. The app starts by itself.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/setup-dark.png">
  <img src="docs/setup-light.png" alt="The first-time setup screen, with three steps and a headset address box" width="480">
</picture>

While SteamVR is running, the app keeps an icon next to the clock. Click it to open the window, or right-click to quit. You can choose your own image for any app in the list.

## If SteamVR has trouble

The part that runs inside SteamVR ([`driver/driver.c`](driver/driver.c)) is very small. It adds no devices, does nothing during each frame, and only starts the app as a separate program, so a crash in the app shouldn't affect SteamVR. If you still have problems:

- In SteamVR's settings, look under **Startup / Shutdown > Manage Add-Ons** and turn `frameiconfix` off.
- Or make an empty file called `off.txt` in `%LOCALAPPDATA%\FrameIconFix\driver\frameiconfix\bin\win64`.
- Or close SteamVR and run **2 Remove driver** from the zip.

SteamVR may also block the driver by itself after a crash. You can turn it back on in the same Manage Add-Ons list.

## Security: read this first

Setup changes two things on the headset:

- **It turns on Steam's remote debugging.** While that's on, any program running on the headset can control Steam as you.
- **It adds an SSH key** to `~/.ssh/authorized_keys`. The key can only reach Steam's debugging ports (8080 and 8081) on the headset, and can't run commands.

The password goes to Windows' own `ssh.exe`. This app never sees or stores it. The app's window is a local page that only answers this PC, and the app contacts nothing but your headset.

## Windows says it's a trojan

Windows Defender has flagged this app. It's unsigned, new, starts other programs and opens SSH connections, which can look suspicious to an antivirus. Don't turn your antivirus off for it. You can:

- read the source, which is all in this repository
- compare the file's SHA-256 with `SHA256SUMS.txt` in the release, using `Get-FileHash FrameIconFix_driver_test.zip` in PowerShell
- build it yourself (below) and compare the result
- send the file to [Microsoft for analysis](https://www.microsoft.com/wdsi/filesubmission)

If you aren't comfortable with it, wait for Valve's fix.

## How it works

Steam's interface on the headset loads each dashboard icon from its own address, `https://steamloopback.host/overlays/thumbnail?key=<overlay key>`. When you stream, the overlay is on the PC, so the headset has no picture for that key.

The app:

1. opens an SSH tunnel to Steam's debugging port on the headset
2. adds a small script to Steam's pages ([`inject.js`](inject.js)) that notices icons Steam doesn't have
3. asks SteamVR on the PC which program owns that overlay, and reads the icon from the program's files
4. sends the picture to the page, which shows it in place of the "?"

Steam never waits for the app, so a lost connection can't blank the icons. No Steam files are changed. If the headset has its own icon for an app, that one is used unless you chose an image yourself.

## Remove it

1. To take this PC's access off the headset too, do this first: while SteamVR is running, click the icon next to the clock, open **Headset** and choose **Remove from headset**. This deletes the SSH key, and turns remote debugging off if setup was what turned it on.
2. Close SteamVR and run **2 Remove driver** from the zip.
3. If you don't use the regular app, delete the folder `%LOCALAPPDATA%\FrameIconFix`.

## Build it

You don't need to: GitHub builds each test release from this branch with [this workflow](.github/workflows/driver.yml). To build it yourself on Ubuntu 24.04, install [Go](https://go.dev/dl/) 1.27.5 and the `clang-18`, `lld-18` and `llvm-18` packages, then run:

```sh
PATH="/usr/lib/llvm-18/bin:$PATH" sh driver/build.sh
```

The result is in `driver/out`. `rsrc_windows_amd64.syso` holds the app's icon and version details, made from `app.rc` with `llvm-rc` and `llvm-cvtres`.

## License

[MIT](LICENSE)
