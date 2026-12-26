# PhotoTin

All your photos, safe and yours. PhotoTin is a self-hosted home for the photos and videos on your phone, for one person
or a whole family. One container, plain files.

<p>
<img src="docs/photos.webp" width="240" alt="Photos by month">
<img src="docs/map.webp" width="240" alt="Photos on a map">
<img src="docs/backup.webp" width="240" alt="What is backed up, and where">
</p>

- **Backs up by itself** from Android and iPhone, over Wi-Fi, also while the app is closed.
- **Plain files:** untouched originals in folders by year. Stop using PhotoTin, and your photos are still there.
- **Search** for what is in a picture, the text in it, people, places and dates. All of it runs on your own server.
- **For a family:** everyone has a private library, and shares the albums they choose.
- **Checks your photos** against damage, and keeps a second copy on another drive if you like.
- **Imports** Google Takeout, Apple's export, and any folder or zip.

This is an early version. Keep another copy of your photos, as you always should.

**Get the app** at [phototin.app](https://phototin.app): Android now, and iPhone soon. The apps are separate from this
repository, which is the server. Any browser works too.

## Run it

You need Docker, on a normal PC or server or an ARM one, such as a Raspberry Pi with a 64-bit system.

```bash
mkdir phototin && cd phototin
curl -O https://raw.githubusercontent.com/tweedjt/phototin/main/compose.yaml
curl -o .env https://raw.githubusercontent.com/tweedjt/phototin/main/.env.example   # set TZ, and where to keep things
mkdir -p photos data    # must be writable by PHOTOTIN_UID, 1000 by default
docker compose up -d
```

Open `http://<server>:8080`, using the server's address rather than `localhost` so that phones can find it, and create the first account.
It asks for a setup code, which only someone who runs the server can see:

```bash
docker compose exec phototin phototin setup-code
```

Or set `PHOTOTIN_USER` and `PHOTOTIN_PASSWORD` to have the account created at startup. They are ignored once an account
exists. On your phone, install the app: it finds the server on your Wi-Fi. Without the app, use Share → Add to Home
Screen in Safari.

Put it behind HTTPS if it can be reached from outside your own network.

To update, run `docker compose pull && docker compose up -d`. To build it yourself, see [compose.build.yaml](compose.build.yaml).
For Kubernetes, there is an example in [deploy/kubernetes.yaml](deploy/kubernetes.yaml).

## Family and friends

Your initial in the top corner opens Settings, and shows who is signed in.

To add a phone, open Settings → Add a phone and scan the code with its camera. It works once, for 10 minutes.

Someone who opens an invite on their phone can go on in the app: there they make a PhotoTin account or use local login, and
join with a name.

The first account is the admin, and invites others under Settings → Family and friends. An invite link works once, for 7 days. Everyone has a private library, and the
admin cannot see other people's photos in the app. An album's owner can share it with people, who can then view and
download everything in it, with locations, and add their own photos. Only a photo's owner can edit or trash it.

An admin can give anyone else a storage limit, and choose the one new accounts start with. A limit counts
the trash too. New uploads that do not fit are refused, and
imports wait until there is room. Lowering a limit never removes anything. Admins see how much each person stores, but
not what.

Someone who loses access to an album takes their photos out of it. Deleting an account leaves its files on disk.

Everyone picks their own theme in Settings, for each device: dark, light, matching the device, terminal, or glass. In the iPhone app, Glass uses Liquid Glass (iOS 26 or later).
To add one, copy a block in `web/themes.css` and name it in `web/theme.js` and `web/people.js`.

## Wi-Fi or cellular data

The apps back up over Wi-Fi only, and wait when there is none. To use cellular data too, open Settings in the app and
turn it on under “Backup from this iPhone”, or “this phone” on Android. Everyone chooses for their own phone.

## Away from home

To let family connect from anywhere, give PhotoTin an address on the internet, through a reverse proxy with HTTPS, a
tunnel, or a VPN such as Tailscale. Then enter it under Settings → Away from home. Phones that signed in on the Wi-Fi
switch to it by themselves, and links and invites use it. `PHOTOTIN_URL` sets the same thing at startup.

Avoid opening port 8080 to the internet directly: without HTTPS, passwords and photos can be read on the way.

## Signing in

Each person can add either of these under Settings → Password and security:

- **Codes** that change every 30 seconds, from the iPhone's Passwords app or any other authenticator. Turning them on
  gives 8 recovery codes, each good for one sign-in.
- **Passkeys**, which replace the password and code with Face ID, a fingerprint or a PIN. Browsers only allow them on
  HTTPS with a domain name (or `localhost`), not on an IP address. If your proxy changes the `Host` header, set
  `PHOTOTIN_URL` to the address people use.

The server can also let people sign in with a **linked Apple account**, without a password. It checks Apple's signature
itself, so nobody else is involved. The button in the app is only a placeholder so far.

Connected apps skip codes, but cannot change passwords, keys or accounts. The password keeps working next to a passkey.

The same page lists every browser, phone and Shortcut that is signed in, and can sign them out.

Locked out? An admin can reset anyone's sign-in under Settings → Family and friends. For the admin's own account, run
`docker compose exec phototin phototin reset-sign-in <name>`.

## Your files

Set these in `.env` to choose where things live on the host:

| Setting | Default | Holds | Back it up? |
|---|---|---|---|
| `PHOTOTIN_PHOTOS` | `./photos` | Untouched uploads, filed by year taken: `2026/20261222-143000_<id>.heic`. Other people's go in `users/<name>/2026/` | Yes |
| `PHOTOTIN_DATA` | `./data` | `phototin.db*`: accounts, albums, edits, trash | Yes, all `phototin.db*` files together |
| | | `cache/`: thumbnails, rebuilt when missing | No |

Without compose, mount any folders you like:

```bash
docker run -d -p 8080:8080 -e TZ=Europe/Paris \
  -v /mnt/photos:/photos -v /mnt/phototin:/data phototin
```

Inside the container, the same two variables change the paths the app uses (`/photos` and `/data`).

Every day the database is copied to `phototin-backups/` in the photo folder, and the last 14 copies are kept. So backing
up the photo folder is enough to restore everything. To restore:

1. Stop PhotoTin.
2. In `PHOTOTIN_DATA`, delete `phototin.db`, `phototin.db-wal` and `phototin.db-shm`.
3. Copy the newest `phototin-backups/phototin-<date>.db` there as `phototin.db`, and start PhotoTin.

This is one copy of your photos. Back up the photo folder somewhere else before deleting anything from the phone.
The copies hold password hashes and code secrets, so keep that backup private.
Upgrades keep a copy of the old database as `phototin.db.before-upgrade-<n>`.
Photos can live on a network share, but keep `PHOTOTIN_DATA` on a local or block volume: SQLite is unreliable over NFS.

## Search

Search finds places, albums, cameras, dates and file names, and what is in the pictures: “dog”, “birthday cake” or
“red car”. It also reads text in photos, such as signs and receipts, in languages with Latin letters. PhotoTin looks at new photos in the background, which takes about 500 MB of memory. The first time through a large library can take a few hours. It all
happens on your server. Descriptions work best in English. Set `PHOTOTIN_RECOGNITION=off` to turn it off. The models
and their licenses are in [models/README.md](models/README.md).

## People

Albums → People groups your photos by the faces in them, once you turn it on. Everyone decides for their own library,
and only they see the result. Add a name to a group to search for it. PhotoTin joins groups that
are clearly one person, and asks when it is not sure. Giving two groups the same name joins them too. To take a photo
out, use Select → Not this person. Turning it off deletes the groups and names.

## Getting around

Hold a photo for quick options. In Select, slide sideways to pick many at once. In a photo, swipe sideways for the next
one, up for its details and down to close it, double tap to zoom, and tap to hide the buttons. Share opens the share
sheet of the phone, where Create link makes a web link instead of sending the photos.

## Your year

Albums → Your years plays a year as a story: how much you kept, the busiest month and day, the places, the people you
named and the best photos. Every card can be shared as a picture. Around New Year, Photos points to it as well.

## Keeping a copy elsewhere

- **On a drive, from the iPhone:** plug a drive into the phone and open Settings → Copy to a drive in the app. The next
  time, only new photos are copied.
- **As a zip, from a browser:** Settings → Download everything, all at once or by year.

Both contain the original files in folders by year, and `photos.csv` with albums, favorites, dates and places.

## A second copy on the server (optional)

A disk can fail, so keep a second copy on another drive:

1. Connect a drive and make a folder on it that `PHOTOTIN_UID` can write to, such as `/media/usb/phototin`.
2. Set `PHOTOTIN_COPY` to that folder in `.env`, and run `docker compose up -d`.
3. In PhotoTin, open Settings → Second copy and start it.

Every file is verified as it is copied, and read back now and then. A photo that gets damaged on the main disk is
repaired from the copy. Deleted photos stay on the copy for 30 days. If the drive is unplugged, nothing is written.
Docker may need `docker compose restart` to see a drive that was plugged in again.

The copy has the same folders as the original, including the database copies. If the main disk fails, set
`PHOTOTIN_PHOTOS` to it and restore the newest database as described above. It protects against a broken disk, not
against fire or theft, so consider keeping another copy somewhere else.

## A copy in PhotoTin Cloud (test version)

PhotoTin Cloud isn't open yet. It keeps a copy of your photos away from home. Your server encrypts everything with [age](https://age-encryption.org) before sending it, with a key that is made on your server and never sent. The cloud can only see how many files there are, how big they are, and when they arrive.

An app that sells plans offers it on the Backup tab, and connects your server by itself. With a connection from elsewhere, `docker compose exec phototin phototin cloud <connection>` starts it. The Backup tab then shows your server and the cloud, each with its own storage. The Backup tab asks you to save your **recovery file**, until you have. If your server is lost, that file is the only way back, and nobody can make you a new one.

To get everything back, put the recovery file next to `compose.yaml` on a new server, before starting PhotoTin there:

```
docker compose run --rm -T phototin phototin restore < phototin-recovery.txt
docker compose up -d
```

If it stops halfway, run it again. Deleted photos stay in the cloud for 30 days. Albums and accounts are sent every day, and within about an hour of new photos.

## Import existing photos

In PhotoTin, open Settings → Import photos and choose the zips from Google Takeout, Apple's privacy page, or any other
zip. Dates, places, favorites and albums that Google and Apple keep outside the photos are matched up, even when they
are in a different zip. Photos that were in the trash are skipped.

Put files or folders in `<PHOTOTIN_PHOTOS>/imports/`, or `users/<name>/imports/` for anyone but the first account. Within about a minute each photo or video is moved to its
year folder and appears in the app after a reload.

- A folder's name becomes an album, so `imports/Hawaii/` fills the album "Hawaii". The folder closest to the file
  counts. Date folders (`2024`, `2024-05`) and camera folders (`100APPLE`) are ignored.
- Copies of photos already in the library are deleted from `imports/`.
- Importing a photo that is in the trash restores it.
- Zips are imported too, and removed once everything in them is in the library.
- Other file types and hidden files stay where they are.
- Only `imports/` is scanned. Anything else in the photo folder is left alone and not shown.
- The files and folders must be readable and writable by `PHOTOTIN_UID`.

## Live Photos

A still and its video are shown as one item when both files are in the library, in whichever order they arrive.
They are matched by the identifier Apple writes in both. Trashing the photo trashes its video too.
Safari's photo picker is expected to send only the still. Copying originals into `imports/` brings both.

## Search and map

Search by town, region, country, album, camera, file name, month, year, or the words photo, video and live.
Words combine, so `hawaii june 2024` works. Place names and the map are built in, so locations are never sent
anywhere. The exception is tapping a photo's coordinates, which opens Apple Maps.

## Sharing

Select photos, or open an album's menu, to make a link that works for 1 day to 1 year. Anyone with the link can view
and save what is in it, without a password. Visitors get a JPEG up to 2048 px for photos and the full video for
videos, both without location, camera or file name. Live Photos are shared as stills.
Links work wherever this server can be reached. Stop them under Albums → Shared links.

## Correcting dates and places

Select photos and tap the pencil, or open a photo's details. The file itself is never rewritten: the correction is
kept in the database and can be undone, and the file moves to the folder for its new year. Downloads therefore still
carry the date and place the file came with.

## Similar photos

Albums → Similar photos groups near-identical pictures, such as resized copies, and suggests keeping the largest file.
Nothing is trashed until you say so.

## Videos

Any format ffmpeg can read is stored, and files are never converted. iPhone videos (HEVC and H.264) play in Safari.
Other browsers may not play HEVC, and none play formats like AVI. Those can still be downloaded.
Behind a reverse proxy, raise its upload size limit or large videos will be rejected.

## Is it set up well?

Settings → Setup check looks for common mistakes, such as folders that would be lost in an update. When PhotoTin can't
start, the page in your browser says why.

## Is it still backing up?

The Backup tab gets a red dot when nothing has been uploaded for 3 days, less than 10 GB is free, or a file is
damaged. Every original is read back and compared with its SHA-256 every 30 days. To repair a damaged file, upload
it again or put a good copy in `imports/`.

## Send new photos from a Shortcut

1. **Find Photos** where *Date Taken* is in the last 7 days.
2. **Repeat with Each** item, and inside it **Get Contents of URL**:
   - URL: `http://<server>:8080/api/assets`
   - Method: `POST`
   - Header: `Authorization` = `Bearer <key>`, using the key from Settings → Password and security → Connect a Shortcut
   - Request Body: `File` = *Repeat Item*
3. In Automation, run it daily with **Run Immediately**.

Overlap is fine, because files already on the server are skipped. Add `?name=…` to the URL to keep the
original filename. If you empty the trash, photos from the last 7 days are uploaded again.

## API

Send `Authorization: Bearer <key>`, or post `name` and `password` to `/api/login` for a cookie.
An asset's `hash` is the SHA-256 of its original file, and works in place of its `id`. A client can use it to check
for a photo before sending it, and to confirm it arrived intact.

| Request | Does |
|---|---|
| `POST /api/assets?name=&modified=` | Uploads the raw request body. 201 new, 200 already stored, 507 over the storage limit. `modified` is Unix ms, used if the file has no date |
| `GET /api/assets/{id}` | One asset, or 404 |
| `PATCH /api/assets/{id}` | `{"favorite": true, "trashed": false}` |
| `GET /api/assets/{id}/original` | The original file. `?download=1` to save it |
| `GET /api/assets/{id}/preview/{thumb,view}` | JPEG preview |
| `GET /api/months?view=` | Months with counts. Views: `library`, `videos`, `favorites`, `trash`. Or `?album=1` |
| `GET /api/assets?view=&month=2026-12` | Assets, newest first |
| `GET`, `POST /api/albums` | Lists albums, or creates one from `{"name": "Hawaii"}` |
| `PATCH`, `DELETE /api/albums/{id}` | Renames or deletes an album. Its photos stay |
| `PUT`, `DELETE /api/albums/{id}/assets/{asset}` | Adds or removes one photo |
| `POST /api/edit` | `{"ids": [], "takenAt": "1985-07-04T12:00:00", "keepSpacing": true, "latitude": 21.3, "longitude": -157.9}`. Also `clearLocation` and `revert` |
| `GET /api/places?search=` | Towns by name, largest first |
| `PUT /api/albums/{id}/people` | Shares an album with `{"ids": [2]}`. `DELETE /api/albums/{id}/people/me` leaves one |
| `POST /api/login` | Form fields `name`, `password`, and `code` if asked for with a 202. With `device`, an app gets a key and session as below |
| `GET /api/session` | Who is signed in, and whether setup is needed |
| `PUT /api/name` | Changes your name |
| `GET /api/devices`, `DELETE /api/devices/{id}` | Everything signed in to your account. `DELETE /api/other-devices` signs out all but this one |
| `POST /api/keys` | A key for a Shortcut |
| `GET`, `POST /api/people`, `DELETE /api/people/{id}` | Accounts. Changes need an admin |
| `GET`, `PUT /api/default-limit` | The limit new accounts start with. Same form field |
| `POST /api/phones` | A one-time link and QR code for a phone: `http://<server>/#phone/<code>` |
| `POST /api/tickets/phone` | Form fields `code` and `device`. Gives an app its own key, and a session for its web view: `{"key": "", "session": "", "name": ""}`. `DELETE /api/phone` with the key removes both |
| `GET`, `PUT /api/address` | Where PhotoTin is reached from outside |
| `GET`, `POST /api/invites`, `DELETE /api/invites/{id}` | One-time invite links |
| `PUT /api/people/{id}/limit` | Form field `limit`, in GB. Empty for none |
| `GET /api/memories?today=2026-12-22` | The same day in earlier years. `GET /api/assets?day=` lists one |
| `POST /api/download` | Form field `ids`, comma separated. Returns a zip of originals |
| `GET`, `POST /api/shares` | Lists links, or creates one from `{"name": "", "ids": [], "days": 7}` |
| `DELETE /api/shares/{token}` | Stops a link |
| `GET /api/similar` | Groups of similar photos. `POST /api/similar/reviewed` with `{"ids": []}` hides a group |
| `POST /api/archives?name=` | Uploads a zip to import. `GET /api/archives` shows the progress |
| `GET /api/export?year=` | A zip of your originals. `/api/export/files` lists them, `/api/export/photos.csv` describes them |
| `GET`, `POST`, `DELETE /api/copy` | The second copy: how it is doing, start and stop |
| `GET /api/status` | Counts, free space, last upload, file problems |
| `POST /api/check` | Checks every file now |
| `GET /api/assets?search=&box=south,west,north,east` | Search and map area. Both combine with the other filters |
| `GET /api/suggestions`, `GET /api/map` | Common places and cameras, and every located photo |
| `DELETE /api/trash` | Permanently deletes what is in the trash |

## Kubernetes

[`deploy/kubernetes.yaml`](deploy/kubernetes.yaml) has everything in one file. Set the image, storage sizes and
address in it, then `kubectl apply -f deploy/kubernetes.yaml`. Keep one replica: SQLite allows a single writer.

## Build an image

For Intel/AMD and ARM, including a Raspberry Pi 4 or 5 with a 64-bit system:

```bash
docker buildx build --platform linux/amd64,linux/arm64 --build-arg VERSION=1.0.0 -t <registry>/phototin:1.0.0 --push .
```

## Develop

```bash
docker build --target test .
```

`places.tsv.gz` and `web/world.json` are prebuilt. To refresh them, download `cities5000.zip` (unzipped),
`admin1CodesASCII.txt` and `countryInfo.txt` from [GeoNames](https://download.geonames.org/export/dump/), and
`ne_50m_land`, `ne_50m_lakes`, `ne_50m_admin_0_boundary_lines_land` and `ne_50m_admin_1_states_provinces_lines`
as GeoJSON from [Natural Earth](https://github.com/nvkelso/natural-earth-vector), then run
`python3 tools/mapdata.py <folder>`.

Place names are from GeoNames (CC BY 4.0). Map shapes are from Natural Earth (public domain).

## Questions, bugs and security

Open an [issue](https://github.com/tweedjt/phototin/issues) for questions, bugs and ideas. Please report a security problem
by email instead, to support@tweedle.co, so that it can be fixed before everyone knows.

## License

The server is free software: [AGPL-3.0](LICENSE). The recognition models have [their own licenses](models/README.md). The photos in the screenshots are
[from Unsplash](docs/CREDITS.md).
