# Security policy

## Reporting a vulnerability

Please do not open a public issue for security problems.

Report vulnerabilities privately through GitHub: on the repository page open
**Security → Advisories → Report a vulnerability** (a private security
advisory). Include:

- the affected version or commit,
- a description of the problem and its impact,
- steps to reproduce or a proof of concept,
- any suggested fix.

You will get an acknowledgement, and the advisory is used to agree on a fix
and a disclosure date. Please give a reasonable time to release a fix before
disclosing publicly.

## Supported versions

Chronicle has not had a tagged release yet. Security fixes are made on the
`main` branch only; run a build of the latest `main`. Once releases exist,
only the latest release will receive security fixes.

## Scope

Of particular interest:

- an MCP client reading or changing calendars beyond its grants and the
  calendar policies,
- bypassing the approval queue,
- server-side request forgery through CalDAV or webhook URLs,
- exposure of stored credentials, tokens or webhook secrets,
- authentication, session or CSRF weaknesses in the admin API,
- tampering with the audit log going undetected.

How Chronicle defends against these is described in
[docs/security.md](docs/security.md).
