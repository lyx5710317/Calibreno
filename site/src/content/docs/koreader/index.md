---
title: KOReader
description: Send books from Calibreno to KOReader over Wi‑Fi. KOReader connects to Calibreno as it connects to calibre, with its built-in Calibre plugin. Also available as plain Markdown at /docs/koreader.md.
---

KOReader can connect to Calibreno the way it connects to calibre: its
built-in **Calibre** plugin finds Calibreno on your network, and you send
books to it from Calibreno's book menu. Nothing needs installing on the
reader.

## Turn it on

On your computer, open **Settings › Transfer settings › KOReader** and
enable the wireless connection. Calibreno shows its local IP address,
port and connection status.

| Status | Meaning |
|---|---|
| Waiting for a reader | Ready; no reader is connected. |
| KOReader (Kobo Libra 2) · 128 books | A reader is connected, with that many books from calibre or Calibreno. |
| Sending 2 of 5… | Books are on their way. |

Calibreno must be open while you connect and send.

## Connect from KOReader

1. Make sure the reader and your computer are on the same Wi‑Fi network.
2. Tap the top of the KOReader screen, then open **🔧 Tools › Calibre ›
   Wireless settings › Server address › Manual**. Enter the computer's
   local IPv4 address and the port displayed in Calibreno.
3. Return to **Calibre › Connect**. Choose a folder for incoming books if
   prompted. Calibreno shows the connected reader.

KOReader treats Calibreno as calibre: its messages say "calibre", and the
books it got from calibre before are listed as on the reader.

## Send books

With a reader connected, right-click one or more books and choose
**Transfer › KOReader**. Calibreno sends the first available format from
the list in KOReader's **Calibre › Wireless settings › File formats**.
The transfer window shows progress and the result for each book.

Books go to KOReader's Calibre folder as `Author Sort/Title - Authors.epub`,
the same names calibre gives them.

**Remove from KOReader (…)**, in the same menu, deletes the chosen books
from the reader, when it has them.

When a book's metadata changes in Calibreno, the reader gets the new title,
authors, tags and series the next time it connects, or at once while it
is connected, as with calibre. KOReader uses them in its calibre search.

## Password and port

Open **Settings › Transfer settings › KOReader**.

- **Require a password** makes readers give it. Set the same password in
  KOReader, under **Calibre** › **Wireless settings** › **Set password**. A reader with a
  wrong password is turned away, and the popover says so.
- **Port** is where Calibreno listens. The default is 9090. If Calibreno
  shows a different port, enter that port in KOReader.

Only one reader connects at a time; another is told Calibreno is busy.

## Troubleshooting

- **KOReader can't find Calibreno.** Check that both devices are on the
  same local network and use the address and port shown in Transfer
  settings. If your firewall asks, allow Calibreno on the local network.
  If calibre's wireless connection is active, turn it off before retrying.
- **"Update the reader's app to connect".** The reader's KOReader is too
  old to stream books; update it.
- **A book wasn't sent.** The message says why: no format KOReader reads,
  or no space left on the reader.

## How it works

Calibreno serves calibre's own wireless device protocol, the one calibre's
"Connect/share › Start wireless device connection" serves. It answers
KOReader's discovery broadcast on the first free port of 54982, 48123,
39001, 44044 and 59678, and listens for the reader on TCP.
