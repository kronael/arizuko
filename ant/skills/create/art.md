---
name: ascii-art
description: "ASCII art: pyfiglet, cowsay, boxes, image-to-ascii."
version: 4.0.0
author: 0xbyt4, Hermes Agent
license: MIT
dependencies: []
platforms: [linux, macos, windows]
metadata:
  hermes:
    tags: [ASCII, Art, Banners, Creative, Unicode, Text-Art, pyfiglet, figlet, cowsay, boxes]

---


# ASCII art

Keep fixed-width art at one glyph width and preview it in a code block.
For a banner, choose a font that stays within the requested width:

```bash
uv run --python 3.14 --with pyfiglet pyfiglet -f small 'Text'
```

For a box or speech bubble, wrap the message to a fixed width before
padding. Use a short Unicode palette for custom shapes. For an image,
resize to the desired column count with height adjusted for character
aspect ratio. Convert to grayscale and map intensity to character density.
Use Pillow with `uv run --python 3.14 --with pillow <script.py>`.
For a QR code, use the `qrcode` package the same way and keep its quiet
zone. Scan the result before delivery.

Adapted from [NousResearch/hermes-agent](https://github.com/NousResearch/hermes-agent),
MIT, 0xbyt4.
