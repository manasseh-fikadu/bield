-- VNC passwords (#163): the password of the VNC server on a Windows machine
-- that can't host Remote Desktop, such as one with Windows Home. Bield signs
-- in to the server with it, so it keeps it as it is, as it keeps a
-- notification channel's password, and only Bield's user can read the
-- database. A Windows machine opens its desktop through VNC while it has a
-- row, and through Remote Desktop without one.
CREATE TABLE vnc_passwords (
    device_id TEXT PRIMARY KEY,
    password  TEXT NOT NULL,
    set_at    INTEGER NOT NULL, -- Unix milliseconds
    set_by    TEXT NOT NULL     -- the admin's login
) STRICT;
