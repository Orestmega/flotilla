# Changelog

## Unreleased

### Before you update from 0.1.0

Your apps, accounts, passwords, tokens and secrets keep working, and nothing has
to be converted. Stop flotilla, replace the file and start it again. These
things work differently now:

- **Other computers in the network need `https://`.** Install the new version on
  every joined computer and start its agent with the new command from
  *Settings → Computers*. Everybody who uses the CLI from another computer runs
  `flotilla login` once more. On the computer itself `http://127.0.0.1:7070`
  works as before, and `--no-tls` brings back plain HTTP.
- **Back up `pki/ca.key`** together with the rest of the data directory. It is
  what other computers trust.
- **Old logs are removed.** The log of an instance now goes away with the
  instance, and the first start also deletes those that 0.1.0 has left behind.
  Copy them first if you still need them.
- **An app ends together with every program it has started.** If you use a
  launcher that starts a program and quits, start the program itself instead.
- `flotilla agent` offers all the memory of its computer instead of 4 GB. Set a
  limit with `--memory` if you want one. Its data moves from the temporary folder
  to `node-<name>` in the data directory.
- A new password also signs out the CLI.
- Logs written by 0.1.0 can contain passwords that were passed as `$(NAME)` in a
  command, and tokens in Git addresses. Change those if other people could read
  the logs.

### New

- **HTTPS out of the box.** flotilla runs its own certificate authority; agents
  and the CLI pin it, like `kubeadm join`. Certificates renew themselves.
- **A reason for every failure.** The page of an app says why it does not run,
  with its logs and versions one click away. New statuses tell an app that is
  starting, an update that has stopped and an app that is down from each other.
- **Logs of a whole app** in one stream, in the dashboard and with
  `flotilla logs deploy/NAME`: a colour for each instance, search, a filter for
  errors and warnings, terminal colours and download.
- **A version history that says what changed**, and a preview of a rollback before
  you confirm it.
- **A real YAML editor** with colours and line numbers. It points at the line
  with the mistake and explains it.
- Dates, durations, counts, events and messages of the server are shown in the
  language of the dashboard.
- Events survive a restart of flotilla.

### Better

- The dashboard looks tidier, reads better and moves more smoothly. An open page
  needs about a fifth of the processor time that it needed before, and a long
  list of instances opens at once.
- The cluster map is drawn anew. Every instance is a dot on the edge of its
  computer with a line of its own from its service, and next to it is what it
  uses. Point at a service, an app or a computer to see only its connections.
- The same alert repeats less and less often, from 5 minutes up to 6 hours. The
  instances of an app share their alerts, and so do the runs of a schedule.
- A finished update is announced once, not after every crash, and repeated starts
  are a single event.
- A new app from Git is built once instead of twice, and `flotilla apply` with the
  same file no longer restarts it. If a look for new commits fails, the page of
  the app says why.
- Health checks with a command get the settings of the app, including `PORT`, and
  end after their timeout.
- The log of an instance is limited to about 20 MB.
- If flotilla is started in the background, without a console, Windows no longer
  opens a terminal window for every program it starts.

### Security

- Nobody can give others more rights than they have, an invite is worth no more
  than the rights of whoever made it, and the last administrator cannot be removed.
- Open streams end when somebody loses access.
- The limit for wrong passwords can no longer be avoided with parallel requests,
  an account of one's own or many IPv6 addresses. New passwords are hashed with
  600,000 rounds of PBKDF2.
- A website that is open in the browser cannot create the first account.
- The cluster token is hidden from read-only roles, is not passed on to apps and is
  only sent to real agents.
- Secrets no longer appear in the logs of apps or in the audit log, and the
  addresses of webhooks no longer appear in errors. Files with secrets are deleted
  together with their instance.

### Fixed

- After a break (flotilla was off, or its computer slept) healthy apps were
  restarted and their computers were reported as offline.
- The program behind `npm start`, `cmd /C` or a shell script kept running, and kept
  its port, when the first process of the app ended.
- A service whose port was busy for a moment stayed without it until flotilla was
  restarted.
- An app could get the port of another program that listens on 127.0.0.1.
- The gateway could fail with a request while routes changed.
- An app could be charged for the memory of programs that it had not started.
- The usage charts of the cluster jumped up and down.
- One secret with an unusual value could hide all others.
- A schedule for a date that does not exist (30 February) kept starting jobs.
- A Git server that did not answer stopped the updates of all apps from Git.
- Going back to an old version of an app in a project made a copy of that version.
- Everything in a YAML file after a line like `--- # comment` was ignored without a word.
- After the cluster token was replaced, opening some logs signed the user out.
- With a full audit log flotilla needed half a minute to start.
- "Too many open files" could stop the dashboard and the API until a restart.

## 0.1.0

First release.
