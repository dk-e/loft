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

It runs on [Vercel](https://vercel.com) as a Go server. This setup lives at <https://drive.dann.my>, and `files.dann.my/` redirects there. Pushes to GitHub deploy it too.

In the Vercel project, set Root Directory to `web` and add `GOFLAGS=-buildvcs=false` (Go can't read the git checkout Vercel builds from). Then run these from the repo root, not `web/`:

```sh
vercel link
vercel env add LOFT_PASSWORD production   # and each variable below
vercel deploy --prod
vercel domains add drive.example.com <project>
```

`vercel.json` runs the server in London (`lhr1`). Change it to the [region](https://vercel.com/docs/regions) nearest your bucket: every listing and change is a few round trips between the two.

Point the domain at Vercel with the DNS record `vercel domains inspect` shows (an `A` record to `76.76.21.21`, DNS only). `web/Dockerfile` also builds an image, if you'd rather host it elsewhere.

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

The session cookie lasts 30 days. Changing `LOFT_PASSWORD` signs everyone out.

### Bucket CORS

Browsers upload straight to R2 and build zips from R2, so the bucket needs a CORS rule for the drive's address (R2 → bucket → Settings → CORS policy):

```json
[{
  "AllowedOrigins": ["https://drive.example.com", "http://localhost:8080", "http://127.0.0.1:8080"],
  "AllowedMethods": ["GET", "PUT", "HEAD"],
  "AllowedHeaders": ["content-type"],
  "ExposeHeaders": ["ETag"],
  "MaxAgeSeconds": 3600
}]
```

### Opening the drive from the bucket's domain

To make the root of your public domain open the drive, add a redirect rule (Rules → Redirect Rules on the zone). Every other path still serves files.

```
(http.host eq "files.example.com" and http.request.uri.path eq "/")  →  302 https://drive.example.com/
```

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

- The server lists the bucket and sends the listing to the browser, which does folders, search and sorting itself. Files the menu bar app uploads show up on the next refresh, or when you come back to the tab.
- The browser keeps a copy of the listing in `localStorage`, so the drive opens instantly and then catches up. Signing out removes it. Changes also show at once and are saved in the background; if saving fails, the real listing is loaded back.
- Thumbnails are small WebP copies kept in the bucket under `_private/.loft/thumbs/`. The first browser to show an image or video without one makes it and uploads it. Images up to 64 KB are used as they are.
- Apart from thumbnails and text previews, file contents never pass through the server, which matters on Vercel since it caps request bodies at 4.5 MB. Viewing and downloading redirect to short-lived signed R2 URLs. Uploads go from the browser straight to R2 with signed upload URLs, in parts for files over 100 MB. Zips are built in the browser.
- The drive's own pages and API live under `/_loft/`.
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
