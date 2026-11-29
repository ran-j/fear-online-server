# Dedicated match server (LokiServer.exe, 32-bit Windows) under Wine on Linux.
#
# Ubuntu 26.04 + WineHQ stable 11 (64-bit prefix, the new WoW64 mode runs the
# 32-bit game). WineHQ's build uses the kernel's /dev/ntsync when the container
# is given it (see compose.yaml), which cuts the CPU each match server needs.
# LokiServer also needs the Visual C++ 2005 MFC runtime (mfc80*.dll), taken from
# Microsoft's own redistributable and checked against its SHA-256.
#
# The game files are NOT in the image: compose mounts your prepared game folder
# at /game, and fear-loki links it into a fresh /work on every start.
#
# Rebuilt from the build history of a working image (that one was made in two
# steps: Wine 9 on Ubuntu 24.04 first, then this Wine 11 image on top of it).
FROM ubuntu:26.04

RUN set -eux; \
    apt-get update -qq; \
    DEBIAN_FRONTEND=noninteractive apt-get install -qy --no-install-recommends \
        xvfb xauth fonts-liberation ca-certificates curl gnupg cabextract; \
    mkdir -pm755 /etc/apt/keyrings; \
    curl -fsSL https://dl.winehq.org/wine-builds/winehq.key | gpg --dearmor -o /etc/apt/keyrings/winehq-archive.key; \
    curl -fsSL -o /etc/apt/sources.list.d/winehq-resolute.sources https://dl.winehq.org/wine-builds/ubuntu/dists/resolute/winehq-resolute.sources; \
    apt-get update -qq; \
    DEBIAN_FRONTEND=noninteractive apt-get install -qy --no-install-recommends winehq-stable; \
    rm -rf /var/lib/apt/lists/*; \
    wine --version; \
    useradd --create-home --uid 10002 loki; \
    mkdir /work /tmp/vc80; \
    chown loki:loki /work /tmp/vc80

COPY fear-loki /usr/local/bin/fear-loki

USER loki
ENV WINEPREFIX=/home/loki/.wine WINEDLLOVERRIDES=mscoree,mshtml= WINEDEBUG=-all

RUN set -eu; \
    cd /tmp/vc80; \
    curl -fsSL https://download.microsoft.com/download/8/B/4/8B42259F-5D70-43F4-AC2E-4B208FD8D66A/vcredist_x86.EXE -o vcredist_x86.EXE; \
    echo '8648c5fc29c44b9112fe52f9a33f80e7fc42d10f3b5b42b2121542a13e44adfd  vcredist_x86.EXE' | sha256sum -c -; \
    cabextract -q -F vcredist.msi vcredist_x86.EXE; \
    cabextract -q vcredist.msi; \
    xvfb-run -a /bin/sh -ec 'wineboot --init; wineserver -w; for library in mfc80 mfc80u mfcm80 mfcm80u; do cp "/tmp/vc80/$library.dll.8.0.50727.6195.9BAE13A2_E7AF_D6C3_FF1F_C8B3B9A1E18E" "$WINEPREFIX/drive_c/windows/syswow64/$library.dll"; done'; \
    ls -l "$WINEPREFIX/drive_c/windows/syswow64/mfc80.dll"

WORKDIR /work
ENTRYPOINT ["/bin/sh", "/usr/local/bin/fear-loki"]
