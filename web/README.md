# Loft drive

A private web drive for your Loft bucket. Browse, search, preview, upload, move, rename, share and delete everything in R2 from a browser.

It is a single Go binary with no dependencies outside the standard library. The web app is built into it.

## Run it on your Mac

If the Loft menu bar app is set up on this Mac, there is nothing to configure. The drive reads the app's R2 settings.

```sh
cd web
go run .
```

Open <http://localhost:8080>. With no password set, it only listens on localhost.

To build a binary instead: `go build -o loft-web .`, then run `./loft-web`.

## Deploy it

Anywhere that runs a container or a Go binary works: Railway, Fly.io, Render, a VPS or a home server. Build from `web/Dockerfile` and set:

| Variable | Value |
| --- | --- |
| `LOFT_PASSWORD` | Password for the drive. **Required** unless it only listens on localhost. |
| `LOFT_R2_ACCOUNT_ID` | Cloudflare account ID |
| `LOFT_R2_ACCESS_KEY_ID` | R2 access key ID |
| `LOFT_R2_SECRET_ACCESS_KEY` | R2 secret access key |
| `LOFT_R2_BUCKET` | Bucket name |
| `LOFT_PUBLIC_URL` | Optional. Your bucket's public domain. Adds "Copy public link". |
| `PORT` / `LOFT_ADDR` | Optional. Where to listen. Platforms usually set `PORT`. |
| `LOFT_R2_ENDPOINT` | Optional. Any other S3-compatible endpoint instead of R2. |

Serve it over HTTPS. Most platforms do this for you. The session cookie lasts 30 days. Changing `LOFT_PASSWORD` signs everyone out.

## What it does

- **Browse** folders in a grid with thumbnails, or as a list. Sort by name, date or size.
- **Search** the whole bucket as you type, across names and folder paths.
- **Filter by type**: images, videos, audio, documents, archives, plus a "Recent" view.
- **Preview** images, video, audio, PDFs and text or code files. Use ← and → to step through them.
- **Upload** by dragging files or whole folders onto the page, or with **New**. Big files go up in parts and show progress.
- **Organise**: new folders, rename, move (or drag onto a folder or breadcrumb), delete.
- **Public or private**: each upload is public or private depending on its type. Choose which in **Settings**. Change a file later with "Make private" or "Make public". The **Private** view lists private files.
- **Share** expiring links (1 hour to 7 days), or copy the public link of a public file.
- **Download** a file, or a zip of folders and selections.

Keyboard: `/` search, arrows to move, `Space` preview, `Enter` open, `F2` rename, `Delete` delete, `⌘A` select all, `⌘↑` up a folder, `Esc` clear.

## How it works

- The server lists the bucket into memory and sends the listing to the browser, which does folders, search and sorting itself. A copy is reused for 20 seconds. Files the menu bar app uploads show up on the next refresh, or when you come back to the tab.
- Viewing and downloading redirect the browser to short-lived signed R2 URLs, so file contents don't pass through the server. Uploads, zip downloads and text previews do pass through it.
- R2 has no folders, only keys. A folder is a key prefix, and an empty folder is a zero-byte `name/` object. When you delete or move the last thing out of a folder, the folder is kept.
- Moving or renaming copies each object to its new key, then deletes the original.

## Public and private files

R2 can only make a whole bucket public, so the drive keeps private files under a hidden `_private/` folder in the bucket. In the drive they sit next to your public files, marked with a lock.

- **Uploads**: by default, images and videos are public and everything else is private. To change this, open **Settings** (the sliders button at the top) and choose Public or Private for Images, Videos, Audio, Documents, Archives and everything else. Settings are stored in the bucket, at `_private/.loft/settings.json`, so every device and every copy of the drive uses the same ones.
- **Changing visibility**: "Make private" or "Make public" moves the file between the two areas. Its old link stops working within a few seconds.
- **How private files stay private**: a Cloudflare firewall rule on your public domain blocks every path that starts with `/_private`. The drive opens private files with signed links, which bypass the public domain.
- **Files from the menu bar app**: these are always public, since the app exists to make shareable links.

The rule this setup uses (Security → WAF → Custom rules on the domain's zone):

```
(http.host eq "files.example.com" and starts_with(lower(http.request.uri.path), "/_private"))  →  Block
```

Keep the bucket's `r2.dev` URL turned off. The rule only covers your custom domain.
