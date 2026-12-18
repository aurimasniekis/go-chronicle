# Connecting calendars

Chronicle reads from and writes to Google Calendar and CalDAV servers. Calendars found on a connected account are
synchronized, but start hidden from MCP clients and unpublished until you set their [policy](/guide/approvals).

<Shot name="calendars" alt="The Calendars page: a connected CalDAV account with its Work, Personal and Family calendars, each with its MCP policy and synchronization state" caption="A connected account and its calendars" />

<Shot name="account-policy" alt="The MCP policy of the Home server account: approval required and the restrictions, for every calendar that does not set its own; Family and Personal set their own" caption="The account's MCP policy covers its calendars, also those it gets later" />

## Google accounts and clients

An account is connected through one Google OAuth client, and keeps refreshing its tokens with it. Connecting an
address that already has an account through another client moves that account to the other client rather than adding
a second copy. With two or more clients set up, *Connect Google* offers each of them and the account card names its
client; with one client the page is unchanged. Choosing a client needs `accounts:manage`. A client that accounts still
use cannot be removed: move or remove those accounts first. Setting up clients is under [Google](#google) below.

<!--@include: ../../docs/integrations.md#providers-->
