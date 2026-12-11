OUT ?= ../../../bin/tokk-approve

.PHONY: build clean
build:
	mkdir -p $(dir $(OUT))
	swiftc -O -o $(OUT) main.swift

clean:
	rm -f $(OUT)
