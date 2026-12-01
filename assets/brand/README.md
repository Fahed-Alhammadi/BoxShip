# BoxShip brand assets

All files are PNG and were made from `boxship-logo-original.png` (the owner's master logo on white).
Edit the original, then regenerate the others; do not edit the derived files by hand.

| File | Size | Use |
| --- | --- | --- |
| `boxship-logo-original.png` | 2172×724 | Master artwork (white background). Source for everything below. |
| `boxship-logo.png` | 2063×555 | Full logo (ship + "BoxShip"), transparent background. README header, website header, light backgrounds, web sign-in page (light mode). |
| `boxship-logo-white.png` | 2063×555 | Full logo for dark backgrounds: navy hull and "Box" turned white, blues kept. Dark mode, web sign-in page (dark mode). |
| `boxship-mark.png` | 1024×1024 | Ship mark only, transparent, centred with about 6% padding. Web app mark (on a white tile: header, Settings, About brand panel), social/OG images. |
| `icon-512.png` | 512×512 | Mark on a white rounded tile (transparent corners). PWA manifest icon, large app tile. |
| `icon-192.png` | 192×192 | Same tile. PWA manifest icon, Android home screen. |
| `apple-touch-icon-180.png` | 180×180 | Mark on a full white square (no rounded corners, no transparency; iOS rounds it). `<link rel="apple-touch-icon">`. |
| `favicon-32.png` | 32×32 | Browser tab favicon. Tighter crop (no wave tail), white rounded tile, lightly sharpened. |
| `favicon-16.png` | 16×16 | Small favicon. Even tighter crop (no mast top, no wave), white rounded tile, sharpened. |

## Brand colours (measured from the logo)

| Role | Hex |
| --- | --- |
| Navy ("Box", bridge) | `#09224a` |
| Hull navy (mid) | `#0e2d59` |
| "Ship" blue, top | `#0b8afc` |
| "Ship" blue, middle | `#015ad0` |
| "Ship" blue, bottom | `#0040b4` |
| Container blue | `#0366df` |
| Wave / highlight cyan | `#1ed9ff` |

## Notes

- Transparency is keyed from the white background with soft, un-premultiplied edges (no white halo).
  White areas that are part of the drawing (the bridge front, the hull highlight lines) stay opaque.
- The icons use a white tile because the navy hull disappears on dark browser tabs and on the
  navy brand colour; a white tile keeps the full-colour mark readable everywhere.

## Copies in the web app (`web/public/`)

The web UI serves its own copies, resized to keep the embedded binary small. Regenerate them after
changing the files here (`sips` on macOS):

| File in `web/public/` | Made from | Used for |
| --- | --- | --- |
| `boxship-mark-256.png`, `boxship-mark-512.png` | `boxship-mark.png`, `sips -Z 256` / `-Z 512` | `Logo` (`web/src/components/Logo.tsx`): the mark on a white rounded tile in the header, Settings, About and the update overlay; the faint motif on the About brand panel. |
| `boxship-logo.png`, `boxship-logo-white.png` | same names, `sips --resampleWidth 640` | `Wordmark`: the sign-in page header (light / dark mode) with the built-in name and logo. |
| `favicon-32.png`, `favicon-16.png` | copied | Browser tab icon (`web/index.html`); `favicon-32.png` is also the built-in fallback when a custom favicon is removed. |
| `apple-touch-icon-180.png` | copied | `<link rel="apple-touch-icon">`. |
| `icon-192.png`, `icon-512.png` | copied | `web/public/manifest.json` icons. |

## Colours in the web app

`web/src/index.css`: accent `#015ad0` in light mode (white text on it 6.2:1), `#3ba1fd` in dark mode
(dark text on it 6.9:1, 6.3:1 on the dark surface). The About brand panel runs `#09224a` →
`#0e2d59` → `#015ad0`; its version capsule is cyan `#1ed9ff` at 15% with `#9fe9ff` text.
