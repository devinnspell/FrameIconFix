#!/bin/sh
# Builds the SteamVR driver version. Needs Go, clang, lld-link and llvm-dlltool.
set -e
cd "$(dirname "$0")"
out="${1:-out}/FrameIconFix SteamVR driver test"
rm -rf "$out" && mkdir -p "$out/frameiconfix/bin/win64"
tmp=$(mktemp -d)
llvm-dlltool -m i386:x86-64 -d kernel32.def -l "$tmp/kernel32.lib"
clang --target=x86_64-pc-windows-msvc -O2 -Wall -Wextra -Werror -ffreestanding -fshort-wchar -fno-builtin \
  -mno-stack-arg-probe -c driver.c -o "$tmp/driver.obj"
lld-link /dll /noentry /nodefaultlib /machine:x64 /Brepro /dynamicbase /highentropyva /nxcompat \
  "/out:$out/frameiconfix/bin/win64/driver_frameiconfix.dll" "$tmp/driver.obj" "$tmp/kernel32.lib" "/implib:$tmp/x.lib"
rm -rf "$tmp"
(cd .. && CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -buildvcs=false -ldflags "-H=windowsgui -s -w") 
mv ../frameiconfix.exe "$out/frameiconfix/bin/win64/FrameIconFix.exe"
cp driver.vrdrivermanifest "$out/frameiconfix/"
cp install.cmd "$out/1 Install driver.cmd"
cp remove.cmd "$out/2 Remove driver.cmd"
cp README.txt "$out/README.txt"
