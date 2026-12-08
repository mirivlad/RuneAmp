FROM emscripten/emsdk:3.1.74@sha256:af45409f3199d88db4b1b03af0098532c8fb33a375ac257463eeb0a622870d06
RUN apt-get update && apt-get install -y --no-install-recommends build-essential python3 pkg-config autoconf automake libtool xa65 && rm -rf /var/lib/apt/lists/*
