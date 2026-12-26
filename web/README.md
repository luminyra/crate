# crate console

The web console of [crate](../README.md#the-console): a single-page application that calls crate's `AdminService` as an operator who signed in at [ward](https://github.com/luminyra/ward). It is a static site, built and deployed apart from crate.

It shows how much each app and purpose stores and the uploads of the last 30 days, with those that were never completed; lists an app's files in every state; and has everything that is known of one, how each app is set up, and the audit log. An administrator also opens, downloads and deletes files, and who has the role for settings adds apps and changes their purposes, daily limits, webhook and keys. Each of these is recorded; everyone else reads.

## Build

Node 24 and pnpm, which `package.json` pins:

```sh
pnpm install --frozen-lockfile
pnpm build          # dist/
pnpm lint && pnpm types:check && pnpm test
```

For live reloading against a running crate, `CRATE_SERVER=http://127.0.0.1:8080 pnpm dev` serves the console and proxies `/v1/` to crate. It needs a `public/config.json`, which git ignores, with `"server": "/"`, and the dev server's address registered as [below](#configure).

## Code

The console has the [console look](https://github.com/luminyra/theme#console-look). Its shell, tables, forms, dialogs, charts and signing in at ward are [@luminyra/console](https://github.com/luminyra/theme/tree/main/console), which Luminyra's consoles share: a change to one is made there, and `package.json` names the commit it comes from. `src/features` holds a folder per page, `src/components` the parts pages share, and `src/lib` the API client, the queries and the logic that `pnpm test` covers. Text is in `src/locales/en.json` and `zh.json`.

`pnpm look` serves the console over made-up data, and lets everyone in; no crate or ward has to run. Changes of settings are kept until it ends. `pnpm test:browser` builds that and opens every page and its states, in both languages and schemes and at three widths, under the policy of `deploy/nginx.conf.template`, and checks them with axe and by the keyboard; run `pnpm exec playwright install chromium` once before.

- **Nothing of a file is read until an administrator asks.** crate records that before it gives an address, which works for five minutes and leaves the page with them. Images show in the page, sounds, videos and PDFs in a tab of their own, and everything else is only downloaded.
- **A page of files may be empty and go on**, as crate looks at a bounded number of files at a time: the console passes over empty pages, ten at a time, and then says that there are more.
- **A save of an app has all of it**, as crate takes it: every purpose and limit as they were read, with the change in place, and the revision that was read. When somebody else saved meanwhile, crate refuses it; the console keeps what was typed and offers to load the newest.
- **A purpose that has files** can be neither removed, renamed nor opened from the backend to the whole app. The console says how many files it has and offers to close it. When the app lacks a purpose that has files, crate refuses every other save of the app, so the console offers to put such purposes back, closed.
- **Secrets are written and never read.** Of those that are saved there is a hint; a new key is shown once.
- **The largest first does not go with an uploader**, so picking one leaves out the other.

## In bridge

[bridge](https://github.com/luminyra/bridge), the console of all services, shows these pages too. It installs this directory from git as `crate-console` and imports `crate-console/embed` (`src/embed.tsx`): the whole console without its frame, a card for its first page, and what crate knows of one user (`src/features/embed`). bridge signs the operator in and picks the app. [Embedding a console](https://github.com/luminyra/theme/blob/main/console/README.md#embedding-a-console) says how the two fit together. For images to show there, bridge's `Content-Security-Policy` needs the same origins as [this one's](#deploy).

## Configure

`config.json`, beside `index.html`, names ward, the console's app there and crate:

```json
{ "issuer": "https://auth.example.com", "client_id": "<the console's app>", "server": "https://crate-admin.example.com" }
```

- `issuer` is ward's `issuer`, the same as crate's `auth.issuer`.
- `client_id` is the ID of the console's app in ward, the same as crate's `console.app`.
- `server` is where crate's `/v1/admin/` is reached: an address, whose crate lists the console's origin in `console.cors_origins`, or `/` for the console's own origin behind one reverse proxy that passes `/v1/admin/` on.
- `look_domain`, optional, is the domain in which the consoles [share the language, the scheme and the theme color](https://github.com/luminyra/theme/tree/main/console#one-look-in-all-of-a-deployments-consoles).

The app in ward is one of its own, with nobody but operators, and needs:

- the console's address, such as `https://files-console.example.com/`, as a redirect URI and a post-logout redirect URI;
- the console's origin among its allowed origins, for the token endpoint;
- no sign-up, so that nobody makes themselves an account;
- users with the role `crate.admin`, who may open and delete files, `crate.settings`, who may change the settings of apps, or `crate.viewer`, who may only read. Neither of the first two includes the other: give both to who does both.

The console is an OpenID Connect public client: the authorization code flow with PKCE, `state` and `nonce`. The tokens stay in the tab's sessionStorage. What an operator may do is decided by crate at every call; the console only leaves out the buttons.

## Deploy

Upload `dist/` and a `config.json` to any static host or CDN, or run the nginx image:

```sh
docker build -t crate-console .
docker run -p 8080:80 -e WARD_ISSUER=https://auth.example.com -e CRATE_CONSOLE_APP=<the console's app> \
  -e CRATE_SERVER=https://crate-admin.example.com \
  -e CRATE_FILES="https://files.s3.eu-central-1.amazonaws.com https://img.example.com" crate-console
```

| Variable | Meaning |
| --- | --- |
| `WARD_ISSUER`, `CRATE_CONSOLE_APP`, `CRATE_SERVER` | required: `issuer`, `client_id` and `server` |
| `CRATE_FILES` | the origins that files are served from, with spaces between them: that of the storage as browsers reach it, which is `storage.public_endpoint` or else `storage.endpoint`, with the bucket's name before the host unless `storage.path_style` is on, and that of `imgproxy.url`. Without it, images open in a new tab only |
| `LOOK_DOMAIN` | `look_domain` |

On another host, set the headers yourself:

- `Content-Security-Policy: default-src 'self'; img-src 'self' data: https://images.luminyra.dev https://auth.example.com https://files.s3.eu-central-1.amazonaws.com https://img.example.com; style-src 'self'; script-src 'self'; connect-src 'self' https://auth.example.com https://crate-admin.example.com; base-uri 'none'; form-action 'none'; frame-ancestors 'none'`, with ward's origin and those of `CRATE_FILES` in `img-src`, and ward's and crate's in `connect-src`;
- `Referrer-Policy: no-referrer`, `X-Content-Type-Options: nosniff` and `X-Frame-Options: DENY`;
- `Cache-Control: no-cache` for `index.html`, `no-store` for `config.json`, and a long immutable lifetime for `assets/`, whose names carry their content hash.

Serve it over HTTPS: the access token travels in every request's `Authorization` header, and browsers offer the cryptography that signing in needs to secure origins alone.
