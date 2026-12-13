<p align="center">
  <img src="docs/icon.png" width="128" alt="Loft icon">
</p>

<h1 align="center">Loft</h1>

<p align="center">
  Screenshots and files to Cloudflare R2, straight from your menu bar.
  <br><br>
  <a href="https://github.com/dk-e/loft/releases/latest"><img src="https://img.shields.io/github/v/release/dk-e/loft" alt="Latest release"></a>
  <a href="https://github.com/dk-e/loft/actions/workflows/ci.yml"><img src="https://github.com/dk-e/loft/actions/workflows/ci.yml/badge.svg" alt="CI"></a>
</p>

---

- **Screenshots upload themselves.** Take one as usual. Loft uploads it and puts it on your clipboard.
- **Drop anything.** Drag a file onto the menu bar icon to upload it.
- **Your bucket, your domain.** Files go to your own R2 bucket and are served from your own URL. No middleman.
- **Recent uploads, one click away.** Copy the link or the file, open it, or delete it from the bucket.

## Install

Download `Loft.dmg` from the [latest release](https://github.com/dk-e/loft/releases/latest), open it and drag Loft into Applications.

Loft isn't notarized, so macOS will block the first launch. Clear the block with:

```sh
xattr -dr com.apple.quarantine /Applications/Loft.app
```

Requires macOS 14 or later.

## Set up R2

1. **Create a bucket.** Cloudflare dashboard → R2 → Create bucket.
2. **Make it public.** Bucket → Settings → Public access. Connect a custom domain (e.g. `files.example.com`) or enable the `r2.dev` URL.
3. **Create an API token.** R2 → Manage API tokens → Create API token, with **Object Read & Write** on that bucket. Copy the Access Key ID and Secret Access Key.
4. **Note your Account ID**, shown on the R2 overview page.

## Configure

Click the Loft icon, then the gear:

| Field | Value |
| --- | --- |
| Account ID | From step 4 |
| Access key | Access Key ID |
| Secret | Secret Access Key |
| Bucket | Bucket name |
| Public URL | Your custom domain or `r2.dev` URL |

Allow folder access when macOS asks. Loft watches the folder macOS saves screenshots to; change it in Settings if you use another.

**Updates:** Loft checks GitHub for a new release at launch and every few hours, and offers it at the top of the menu. Turn on **Install updates automatically** to have it install and relaunch on its own, once no uploads are running. **Check Now** in Settings checks right away.

**Copy link instead of file:** by default a new screenshot goes on the clipboard as an image. Turn this on to get its link instead.

## Web drive

`web/` is a private, Google Drive–style web app for the same bucket. Browse, search, preview, upload, move, share and delete your files from any browser. On a Mac with Loft set up, run it with:

```sh
cd web && go run .
```

Then open <http://localhost:8080>. The hosted copy is at <https://drive.dann.my>, on Vercel. To deploy your own, see [web/README.md](web/README.md).

## Build from source

Requires Swift 5.10+ (Xcode or `xcode-select --install`).

```sh
git clone https://github.com/dk-e/loft.git
cd loft
./build.sh
```

This builds `Loft.app`, installs it to `~/Applications` and launches it.

To build the installer DMG: `pip install dmgbuild`, then `./build.sh --release && ./scripts/make-dmg.sh`.

## Releasing

Push a version tag and CI builds a universal app, packages the DMG and publishes the release:

```sh
git tag v0.1.0 && git push origin v0.1.0
```

## Notes

- Uploads get a random 8-character name, e.g. `files.example.com/aB3xK9mQ.png`.
- Settings are kept in two places, Loft's preferences (`~/Library/Preferences/app.loft.Loft.plist`) and `~/Library/Application Support/Loft/config.json`; if one is lost, Loft restores it from the other. Both hold your secret key and are readable only by you. Upload history lives in the same folder.

## License

[MIT](LICENSE)
