# Security policy

## Supported versions

Only the latest release gets security fixes. Upgrade to it before reporting, if you can.

## Reporting a vulnerability

Report it privately through GitHub: open the repository's **Security** tab and choose **Report a
vulnerability**. Never open a public issue or pull request for a security problem.

Include:

- the affected version (or commit);
- the steps to reproduce it;
- what an attacker could do with it.

You can expect an answer within a week. Once a fix is released, the advisory is published with credit to you,
unless you'd rather not be named.

## Scope

This repository: the webmail, the admin app, auth and their published images. Problems in the install script
belong to [the installer](https://github.com/eigenpost/installer/security), and in Eigenpost's mail server to
[its mox](https://github.com/eigenpost/mox/security). Problems in other mail servers it
connects to belong to their makers; report those to them.

There is no bug bounty.
