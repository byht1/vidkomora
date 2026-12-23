# Security

## Report a vulnerability

Use "Report a vulnerability" on the Security tab of the GitHub repository. Do
not open a public issue. Only the newest version gets fixes.

## What VidKomora does

- Login is always on. There is no default password. The first administrator needs a one-time code from the container log.
- Passwords use argon2id. Login attempts are limited. Changes need a CSRF token and the same origin.
- yt-dlp and ffmpeg run without a shell, with a clean environment and without root.
- All their traffic goes through an internal proxy. It resolves each name itself, refuses private addresses, and connects to the address it has checked. Redirects and DNS rebinding meet the same rule.
- Cookies are files with mode 0600. The API and the log never return them.
- A yt-dlp update is installed only when its GPG signature and SHA-256 are right.
- There is no telemetry. The daily version check asks only GitHub and can be turned off.

## Residual risks

- **The proxy is a rule, not a wall.** yt-dlp, ffmpeg and Deno are told to use it. A program taken over through a bug in a media parser could open a direct connection and reach your home network. For strong isolation put the container into its own network, and block private addresses in the firewall.
- **A public server can forward a request** into a private network that it reaches. The proxy sees only the first address, and it does not read HTTPS traffic.
- **Site code runs in Deno.** YouTube needs it. yt-dlp starts Deno without permissions, but an error in Deno itself stays possible.
- **All jobs share one system user.** A taken over yt-dlp can read the database, the cookies and the finished files. Use separate accounts for cookies, not your main one.
- **Exceptions open the network.** Every address in "Allowed local addresses" can be reached by any link a user pastes, and through redirects.
- **The site sees your address.** Downloads come from the IP of your server.
- **`VIDKOMORA_NO_LOGIN_NETWORKS` replaces the password with the network address.** Every device in that network, also an infected one, has full access. It is off by default.
- **Without HTTPS** a password and a session can be read in the network. Use a reverse proxy with HTTPS outside your home.
- **A user can fill the disk or the processor** within the limits in Settings.
- **An administrator token with full access** can add downloads. Settings, cookies and accounts need a browser login.
