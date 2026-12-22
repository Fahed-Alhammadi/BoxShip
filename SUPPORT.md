# Getting help

BoxShip is made by one person. A question with the right details gets a good answer much sooner.

## Look here first

`docker compose logs boxship`, in the folder with `docker-compose.yaml`, often names the problem in one line.

| What you see | Try this |
| --- | --- |
| The container stops right after the start | Read the log. Usual reasons: the example password is still in `.env`, the password is shorter than 12 characters, or a setting and its `_FILE` form are both set |
| The page does not open | See if it runs with `docker compose ps`, and if the firewall lets port 8080 through. If another program has the port, change the left number: `"8081:8080"` |
| Your own host shows as unreachable | BoxShip is not allowed to use the Docker socket. The log says so. On some desktop systems `PUID=0` in `.env` is needed ([why](docs/guide.md#how-the-container-starts)) |
| A new host stays on "Pending" | Look at the agent's log on that host. The server address must be the final one, with `https://` if you use it, because the agent does not follow redirects ([more](docs/guide.md#adding-a-remote-host)) |
| Logs, console or stats stay empty behind a proxy | The proxy has to pass WebSockets and the original `Host` header ([examples](docs/guide.md#behind-a-reverse-proxy)) |
| Everybody is told "too many failed attempts" | Behind a proxy, all visitors share its address. Set `BOXSHIP_TRUSTED_PROXIES` ([how](docs/guide.md#behind-a-reverse-proxy)) |
| Downloading a database backup gives error 403 | Some proxy firewalls block addresses that end in `.db`. Allow them for BoxShip |
| Stacks says the folder is missing | The stacks folder must be mounted at the same path on both sides. The page shows the line to add ([more](docs/guide.md#stacks)) |
| The charts have no network traffic | Add the line `/proc:/host/proc:ro` to the volumes ([more](docs/guide.md#metrics)) |
| There is no passkey button | Browsers allow passkeys only over HTTPS with a host name, or on `localhost` ([more](docs/guide.md#passkeys)) |
| An image is "Not checked" for updates | It is pinned by digest, was built on the host, or its container is stopped ([more](docs/guide.md#image-updates)) |
| Nobody can sign in | Use the `users` command on the server ([how](docs/guide.md#locked-out)) |

The [documentation](docs/README.md) has the rest.

## Ask

- **A question or a problem:** [open an issue](https://github.com/Fahed-Alhammadi/BoxShip/issues/new/choose). Look through the
  [existing ones](https://github.com/Fahed-Alhammadi/BoxShip/issues?q=is%3Aissue) first, also the closed ones.
- **A security problem:** [report it privately](https://github.com/Fahed-Alhammadi/BoxShip/security/advisories/new).

Please leave out passwords, tokens, your server's address and other personal data.

Only the [latest release](https://github.com/Fahed-Alhammadi/BoxShip/releases/latest) is supported. If yours is older, update
first: the problem may be gone.
