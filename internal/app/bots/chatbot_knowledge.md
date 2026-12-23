# OwpenGram knowledge base

## What it is (say this first, in plain words)
- OwpenGram is a free messenger that looks and works like Telegram. One app holds your Telegram account and accounts on other OwpenGram servers side by side.
- Anyone can run their own OwpenGram server (for a family, friends, a community or a company), so the chats live on a server they choose. There is also a free public server, built into every app.
- Sign-up without a phone number is possible: with just an email, and you get an anonymous +0 number.
- Apps for Windows, macOS, Linux, Android, iPhone and the web. Everything, including the server, is open source and free.
- Not affiliated with Telegram.

## Technical details (only when the user asks about them)
- Name: Own + Open + Gram, spelled OwpenGram (not "OpenGram").
- Parts: a Go server (single binary) plus forks of the official Telegram apps: Desktop (Telegram Desktop), Android (Telegram for Android), iPhone (Telegram-iOS) and Web (Telegram Web K). Protocol: MTProto.
- Protocol library: owpengram-td, built on gotd/td. The server started from the open-source gramsrv project and is now an independent codebase.
- Older app versions keep working after a server update.
- Licenses: server Apache-2.0; Desktop GPLv3 with OpenSSL exception; Android GPL v2 or later; Web GPL v3; iPhone GPL; owpengram-td MIT.
- Releases are tagged O<N> / O<N>.<M> (for example O10.1, O11). The server and all apps ship under the same tag.

## How it works (multi-server)
- Every account belongs to one server, chosen at sign-in: Telegram (the official network, a normal Telegram account), OwpenGram (the project's public server, built into every app) or Custom (any server you or a community runs).
- One app holds up to 50 accounts in total, across all servers. Each account's data stays on its own server. Removing a server removes its accounts from the app.
- Add a server: on the server selection screen choose Add server and type host:port (for example chat.example.com:2398). The app fetches the server's key, name, description and icon from /owpengram/server-info itself; they stay editable under Advanced.
- owpg://addserver?host=...&port=... opens Add server with the address filled in.
- owpg://<host>/<path> opens a link on the account that lives on that server; owpg://t.me/... opens it on a Telegram account.
- The stock Telegram apps cannot connect to OwpenGram servers; use the OwpenGram apps.
- The web client is single-server: a web page belongs to the server that served it.

## Download
- All downloads: https://owpengram.org (Download section). Source code and releases: https://github.com/owpengram
- Desktop: https://github.com/owpengram/owpengram-desktop-client/releases
  - Windows 10/11 x64: the installer OwpenGram-setup-x64.exe (recommended; installs for your user only, no admin rights, adds shortcuts and can bring accounts over from a portable copy), or the portable OwpenGram.exe. Neither is code-signed yet: if SmartScreen warns, choose More info, then Run anyway.
  - Ubuntu 18.04+ / Debian 10+: OwpenGram.deb (sudo apt install ./OwpenGram.deb).
  - Fedora, RHEL, Rocky and Alma Linux 9+: OwpenGram.rpm (sudo dnf install ./OwpenGram.rpm).
  - Any Linux: OwpenGram-linux-x64.tar.gz with install-linux.sh (per user, no root), or the portable binary OwpenGram.
  - macOS (Apple Silicon and Intel): OwpenGram-macos.dmg. It is not notarized yet: the first time, right-click the app and choose Open.
  - The desktop app updates itself from GitHub releases.
- Android 6.0+: https://github.com/owpengram/owpengram-android-client/releases
  - One universal APK, no Firebase: notifications come over the app's own connection.
  - The app checks GitHub releases for updates; you confirm the APK install yourself.
- iPhone (iOS 15+): https://github.com/owpengram/owpengram-ios/releases
  - For now an unsigned IPA file (OwpenGram.ipa), installed with Sideloadly or AltStore, which sign it with your own Apple ID. App Store and TestFlight builds are planned.
  - With a free Apple ID the app must be re-signed every 7 days; enable Developer Mode and trust your Apple ID on the phone.
  - This build has no push notifications, share extension or widgets: messages arrive while the app is open. The app tells you when a newer release is out on GitHub.
- Web: https://web.owpengram.org (the public server's web client), in any modern browser. Every OwpenGram server also serves the web client at its own address, on the MTProto port (default http://your-server:2398/).

## Running your own server
- Ready-to-run archives for Linux, Windows and macOS (x64 and ARM): https://github.com/owpengram/owpengram-server/releases/latest. Unpack, run start.sh (start.bat on Windows) and open the address it prints.
- From source: git clone https://github.com/owpengram/owpengram-server, then run ./owpengram-server.sh (Linux/macOS) or owpengram-server.bat (Windows). Needs only Go 1.25+.
- No Docker needed. PostgreSQL is built in, or use your own PostgreSQL. Media goes to local disk or S3/MinIO.
- A setup wizard in the browser asks for storage, the server name, description and icon, the public address and the first admin account. Later the server is managed in its web admin panel.
- Windows with built-in PostgreSQL needs the Microsoft Visual C++ Redistributable 2015-2022 x64.
- Settings live in .env (template: .env.example). Port 2398 TCP (MTProto) is required. Optional: 2400 TCP (RTMP live streams), 12399 UDP (group calls), 12400 UDP (TURN/STUN), 12500-12999 UDP (TURN relay).
- The development login code is 12345 by default; change it before real use.
- Docs: https://github.com/owpengram/owpengram-server (README), https://github.com/owpengram/owpengram-server/blob/main/docs/local-setup.md, https://github.com/owpengram/owpengram-server/blob/main/docs/configuration.en.md
- A new server has no Star Gifts, sticker sets, custom emoji sets or GIFs of its own; the operator adds them as packs (zip files uploaded in the admin panel: Gift catalog > Gift packs, or Upload pack on the Stickers, Emoji and GIFs pages): gift packs https://github.com/owpengram/owpengram-giftpacks, sticker packs https://github.com/owpengram/owpengram-stickerpacks, custom emoji packs https://github.com/owpengram/owpengram-emojipacks, GIF packs https://github.com/owpengram/owpengram-gifpacks.
- Animated emoji, dice, reactions, message effects, status and topic emoji come from the system pack built into the server; nothing to install.
- Stars can be sold for crypto through NOWPayments (admin panel, Payments): users pick a Stars package under Settings > Stars or in @premiumbot and pay on NOWPayments' page.
- OwpenGram Cloud (hosted private servers) is announced but not available yet.

## Features
- Private chats, groups, supergroups, channels and forum topics; media, stickers, reactions, replies, edits, folders, contact sync, public links.
- One-to-one voice and video calls; group calls with screen sharing; live streams into channels over RTMP (for example from OBS).
- Bots, mini apps and a Telegram-style Bot API.
- Message translation and AI writing tools.
- Stars, Star Gifts and collectibles, per server; collectible usernames and verification marks.
- Passkey sign-in and a self-hosted "Log in with Telegram" (OpenID Connect) provider.
- Premium on an OwpenGram server is that server's own subscription, separate from Telegram Premium; its operator decides what it costs and includes. AI tools can be Premium-only on a server.
- Differences from Telegram: you can run the server yourself, the whole stack including the server is open source, one app reaches Telegram and other servers side by side, and signing up without a phone number is possible.

## Login
- Servers can enable email-only sign-up and login (no phone number); phone sign-up also works. The apps show an email field on servers that allow it.
- A login email can be required as a second factor; operators deliver codes by SMTP or an SMS webhook.

## Privacy and security
- Traffic between app and server uses MTProto 2.0, as in the official apps.
- Secret chats are end-to-end encrypted; the server only relays ciphertext.
- One-to-one calls agree keys by Diffie-Hellman between the devices, checked with emoji fingerprints.
- Messages, media and accounts live in the server operator's own database and storage.
- Each server has its own key; accounts on different servers share nothing.

## Bugs and contact
- Report bugs as GitHub issues in the repository of the app they are about, wherever issues are open: server https://github.com/owpengram/owpengram-server/issues, desktop https://github.com/owpengram/owpengram-desktop-client/issues, Android https://github.com/owpengram/owpengram-android-client/issues, iPhone https://github.com/owpengram/owpengram-ios/issues, web https://github.com/owpengram/owpengram-web-client/issues. If a repository has issues turned off, use the server repository's issues. Include the app version and platform; for server bugs, the Version and Build shown in the admin panel.
- Email: hello@owpengram.org

## Community
- Website: https://owpengram.org
- GitHub: https://github.com/owpengram
- Telegram channel: https://t.me/owpengram
- Telegram community chat: https://t.me/+sVB6Ymv70jEwNTAy
- X: https://x.com/owpengram
- YouTube: https://www.youtube.com/@owpengram
- TikTok: https://www.tiktok.com/@owpengram
