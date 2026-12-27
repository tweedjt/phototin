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

## More

[The guide](docs/guide.md) covers the rest, such as:

- [Family and friends](docs/guide.md#family-and-friends), and [reaching it away from home](docs/guide.md#away-from-home)
- [Where your files are](docs/guide.md#your-files), and how to back them up and restore them
- [Importing photos](docs/guide.md#import-existing-photos) from Google, Apple or a folder
- [The API](docs/guide.md#api)

The [changelog](CHANGELOG.md) says what is new in each version. The code is in [server](server).

## Questions, bugs and security

Open an [issue](https://github.com/tweedjt/phototin/issues) for questions, bugs and ideas. Please report a security problem
by email instead, to support@tweedle.co, so that it can be fixed before everyone knows.

## License

The server is free software: [AGPL-3.0](LICENSE). The recognition models have [their own licenses](server/models/README.md). The photos in the screenshots are
[from Unsplash](docs/CREDITS.md).
