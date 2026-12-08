#!/bin/bash
set -euo pipefail
source /emsdk/emsdk_env.sh >/dev/null
mkdir /tmp/runeamp-sid-src
tar xf /source.tar.gz -C /tmp/runeamp-sid-src
cd /tmp/runeamp-sid-src/libsidplayfp-wasm-1.1.1-complete-source
root=$PWD
python3 /patch/inspect-patch.py "$root"
p="$root/libsidplayfp-wasm/scripts"
python3 "$p/apply-thread-guards.py" "$root/libresidfp"
python3 "$p/apply-thread-guards.py" "$root/libsidplayfp"
python3 "$p/apply-sid-write-hook.py" "$root/libsidplayfp"
python3 "$p/apply-sidlite-buffer-guards.py" "$root/libsidplayfp"
cd "$root/libresidfp"
autoreconf -vfi
emconfigure ./configure --prefix=/opt/runeamp-sysroot --disable-shared --enable-static --disable-dependency-tracking CFLAGS=-O3 CXXFLAGS="-O3 -fwasm-exceptions"
emmake make -j4
emmake make install
export PKG_CONFIG_PATH=/opt/runeamp-sysroot/lib/pkgconfig
cd "$root/libsidplayfp"
sed -i 's/AX_PTHREAD(\[\], \[AC_MSG_ERROR("pthreads not found")\])/AX_PTHREAD([], [])/' configure.ac
autoreconf -vfi
emconfigure ./configure --disable-shared --enable-static --without-gcrypt --without-exsid --without-usbsid --disable-dependency-tracking CFLAGS=-O3 CXXFLAGS="-O3 -fwasm-exceptions" RESIDFP_CFLAGS="$(pkg-config --cflags libresidfp)" RESIDFP_LIBS="$(pkg-config --libs libresidfp)"
grep -q '^#define HAVE_RESIDFP 1' src/config.h config.h 2>/dev/null || exit 1
emmake make -j4
em++ "$root/libsidplayfp-wasm/src/bindings/bindings.cpp" src/.libs/libsidplayfp.a -I./src -I./src/sidplayfp -I./src/sidtune -I./src/builders/sidlite-builder -I./src/builders/residfp-builder $(pkg-config --cflags --libs libresidfp) --bind -fwasm-exceptions -sASSERTIONS=0 -O3 -sMODULARIZE=1 -sEXPORT_NAME=createLibsidplayfp -sEXPORT_ES6=1 -sALLOW_MEMORY_GROWTH=1 -sFORCE_FILESYSTEM=1 -sENVIRONMENT=web,worker,node -sDYNAMIC_EXECUTION=0 -sDEFAULT_LIBRARY_FUNCS_TO_INCLUDE='[$ccall,$cwrap]' -sEXPORTED_RUNTIME_METHODS='[FS,PATH,cwrap,ccall]' -o /dist/libsidplayfp.js
sed -i '4s/[[:blank:]]*$//' /dist/libsidplayfp.js
chmod 644 /dist/libsidplayfp.{js,wasm}
if [[ -n "${HOST_UID:-}" && -n "${HOST_GID:-}" ]]; then chown "$HOST_UID:$HOST_GID" /dist/libsidplayfp.{js,wasm}; fi
