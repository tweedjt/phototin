# Changelog

What is new and what was fixed in the server. To update, run `docker compose pull && docker compose up -d`.

## 0.12.1 · 2026-12-29 · Fits tablets

Fixed:
- The search field no longer covers the menu on tablets and computers. On a wide screen it has a row of its own.
- On a tablet held upright, the menu is at the bottom, so that it doesn't touch the buttons at the top.

## 0.12.0 · 2026-12-26 · The trash clears itself

New:
- What is in the trash is deleted after 30 days, and every photo there shows how many days it has left. What is in your trash now gets 30 days from this update.
- `PHOTOTIN_TRASH_DAYS` changes that, and 0 turns it off.
- Two small prints beside the tin on the sign-in page lead to the app and to GitHub.

## 0.11.2 · 2026-12-26 · Faster tabs, and a better look for sharing

New:
- Tabs open right away with what was there before, and update when something is new. On an iPhone away from home, the map went from half a second to less than a tenth.
- Pages and lists are compressed on the way, and the browser keeps what did not change.
- “Share a link” shows the photos you are sharing, and how long the link works is one tap.
- A finished link can be sent right away, where the browser or phone allows that.
- The other small windows, such as “Add to album” and “Edit date and place”, look the same. On a phone they come up from the bottom, and stay above the keyboard.

## 0.11.1 · 2026-12-26 · Fixes for the menu on a photo

Fixed:
- Holding a photo: the bar at the bottom of the iPhone app no longer covers “Move to trash” with the Glass theme.
- The photos behind that menu no longer scroll while it is open.

New:
- This changelog. Commits and tags say what changed too.

## 0.11.0 · 2026-12-26 · Hidden photos

New:
- Hide photos and videos: hold one and choose Hide. It leaves your library, albums, search, map and shared links, and waits in Albums → Hidden, behind Face ID in the app or your password in a browser.
- See what fills PhotoTin Cloud: the Backup tab shows photos, videos and trash for the cloud too, like it does for your server.

Fixed:
- A wrong password in Settings says so, instead of also blaming the name.

## 0.10.0 · 2026-12-26 · Bring back a lost server

New:
- Bring back my photos: if your server is lost and you had a copy in PhotoTin Cloud, connect a new server in the app and tap one button. Albums and accounts are there right away, and the photos follow, newest first.

Fixed:
- A restored server has its import folders again.

## 0.9.0 · 2026-12-26 · Keys look after themselves

New:
- The app keeps the key to a copy in PhotoTin Cloud with your own passwords, so you don't have to look after a file.

Fixed:
- A new server can no longer replace the cloud copy of an earlier one by accident.
- After new photos, a restore knows about them within a few minutes instead of an hour.

## 0.8.0 · 2026-12-26 · The first public version

- The server, as an image for normal and ARM machines: `ghcr.io/tweedjt/phototin`. The README says how to start it.
- The Android app is at [phototin.app](https://phototin.app). The iPhone app is on its way.

It is early. Keep another copy of your photos, and please open an issue when something doesn't work.
