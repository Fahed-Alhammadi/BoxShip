# Everyday use

Where to find things, and how the common jobs go. The [guide](../guide.md) has every detail.

## Find your way

The host you look at is named at the top of the menu; click it to change to another one. The menu below it is about that host.
Pages change by themselves, you do not have to reload them. The top bar says **Live** while that works
([more](../guide.md#live-pages)).

| In the menu | What is there |
| --- | --- |
| **Dashboard** | The host at a glance: CPU, memory, disk and network, a tile for each kind of thing on it, what needs attention, its stacks and what happened last |
| **Containers** | All containers with state, stack, ports, CPU and memory, and symbols for logs, details, stats and console |
| **Stacks** | Your Compose projects, and the ones somebody started by hand |
| **Updates** | Which containers and stacks are behind, and what was updated before |
| **Activity** | What happened on the host. Health checks and BoxShip's own helpers are left out unless you ask for them |
| **Images, Ports, Networks, Volumes** | The parts containers are made of |
| **Resources, GPUs** | Charts of the host, and its NVIDIA cards. GPUs is there only when the host has one |
| **Templates, Registries** | Ready-made apps, and saved logins for image registries |
| **Hosts, Maintenance, Users & teams, Settings** | All your hosts, updates of BoxShip itself, people, and everything you can set |

`Ctrl K` (or `⌘ K`) searches pages and containers on every online host.

## Look into a container

Click its name in **Containers**. The tabs show an overview, live **logs**, live **stats** with their history, a **console**, the
running **processes** and the full **inspect** output. Values of environment variables stay hidden until you ask for them.

A published port is a link that opens the app. For a remote host, enter its address once under **Host settings**.

## Start, stop or remove several at once

Tick the rows, and a bar with the possible actions takes the place of the search field. Remove always asks first and lists the names. One that
fails does not stop the rest ([more](../guide.md#selecting-several-items)).

## Change a container

Open it and edit its settings in the form. Docker cannot change most settings of an existing container, so BoxShip makes a new one
with the same name, networks and volumes.

## Run an app with Compose

1. Open **Stacks** and create a stack, or pick one from **Templates**.
2. Write `compose.yaml` and `.env`. Errors and warnings appear at their line while you type.
3. Choose **Save and deploy** and watch the output.

A project that already runs shows up as external. **Adopt** brings it into BoxShip under the same name, after you have seen the
file ([more](../guide.md#stacks)).

## Update

1. Open **Updates**. BoxShip checks every 6 hours. **Check now** checks right away and never updates anything.
2. Choose **Review** on one row, or **Review** at the top for all of them. You see what restarts, and in which order.
3. Choose **Update**. BoxShip runs exactly that list, and shows how far it is.

If a new version does not start or turns unhealthy, the old container comes back by itself. If it runs but you do not like it,
**Roll back** on its page brings the old version back, for 7 days unless you change that. Data is never rolled back.

An administrator can switch on **Automatic** for a container or a stack. It then follows new images at the scheduled check
([more](../guide.md#image-updates)).

## Give somebody access

Under **Users & teams**, create a user and choose the hosts they may use, directly or through a team. Inside a host they have full
control, and that means root on it. Everybody can turn on two-factor sign-in and add passkeys under **Settings → Account**.
