# Frame Icon Fix

A temporary fix for the "?" icons that PC overlay apps show in the Steam Frame dashboard while you stream from a PC. See [ValveSoftware/openvr issue #1942](https://github.com/ValveSoftware/openvr/issues/1942).

It's a small Windows app that runs on the PC you stream from and gives the headset each program's own icon. It has been used with fpsVR and OVR Advanced Settings on one Steam Frame, so expect rough edges.

This is an unofficial community tool. It isn't made or endorsed by Valve, and it was written with the help of an AI assistant.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/window-dark.png">
  <img src="docs/window-light.png" alt="The app window: four overlay apps listed with their icons, and a Start with Windows option" width="480">
</picture>

*The app's window, shown with sample apps.*

> **This branch has an experimental SteamVR driver.** The driver only starts the app when SteamVR starts, and the app closes itself when SteamVR closes, so nothing runs in between. The icon work stays in a separate program. It has only been used on one PC so far. See [`driver/README.txt`](driver/README.txt) to install or remove it, [`driver/driver.c`](driver/driver.c) for the part that runs inside SteamVR, and [`driver/build.sh`](driver/build.sh) to build it. For normal use, get the release from the main branch.

## What you need

- A 64-bit Windows PC with SteamVR and the Windows OpenSSH Client
- A Steam Frame on the same network as the PC

## Set up

1. On the headset, open **Settings > System** and turn on **Developer Mode**. On the **Developer** page that appears, choose **Set User Password**.
2. Download `FrameIconFix.exe` from this repository's Releases page and put it in a folder where it can stay.
3. Open it and choose **Set up headset**. A console window asks for the headset password once. The first time, it also asks whether to trust the headset.
4. Restart the headset if the app asks you to.
5. Turn on **Start with Windows** if you want it ready before every stream.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/setup-dark.png">
  <img src="docs/setup-light.png" alt="The first-time setup screen, with three steps and a headset address box" width="480">
</picture>

The app keeps an icon next to the clock. Click it to open the window, or right-click to quit. You can choose your own image for any app in the list.

## Security: read this first

Setup changes two things on the headset:

- **It turns on Steam's remote debugging.** While that's on, any program running on the headset can control Steam as you.
- **It adds an SSH key** to `~/.ssh/authorized_keys`. The key can only reach Steam's debugging ports (8080 and 8081) on the headset, and can't run commands.

The password goes to Windows' own `ssh.exe`. This app never sees or stores it. The app's window is a local page that only answers this PC, and the app contacts nothing but your headset.

## Windows says it's a trojan

Windows Defender has flagged this app. It's unsigned, new, starts with Windows and opens SSH connections, which can look suspicious to an antivirus. Don't turn your antivirus off for it. You can:

- read the source, which is all in this repository
- compare the file's SHA-256 with `SHA256SUMS.txt` in the release, using `Get-FileHash FrameIconFix.exe` in PowerShell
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

1. Open **Headset** in the app's window and choose **Remove from headset**. This deletes the SSH key, and turns remote debugging off if setup was what turned it on.
2. Turn off **Start with Windows** and choose **Quit**.
3. Delete `FrameIconFix.exe` and the folder `%LOCALAPPDATA%\FrameIconFix`.

## Build it

With [Go](https://go.dev/dl/) 1.27.5, in PowerShell:

```powershell
$env:CGO_ENABLED = "0"; $env:GOOS = "windows"; $env:GOARCH = "amd64"
go build -trimpath -buildvcs=false -ldflags "-H=windowsgui -s -w" -o FrameIconFix.exe .
```

The same Go version should produce exactly the same file as the release. There are no third-party packages. `rsrc_windows_amd64.syso` holds the app's icon and version details, made from `app.rc` with `llvm-rc` and `llvm-cvtres`.

## License

[MIT](LICENSE)
