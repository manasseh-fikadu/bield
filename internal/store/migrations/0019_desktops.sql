-- Desktops in the browser (#74): the machines an admin let Bield open the
-- screen of. A machine is on while it has a row, and opening its desktop
-- fails without one.
CREATE TABLE desktops (
    -- The ID SSH access is kept under: the device's ID, or HubID for the
    -- machine Bield runs on.
    device_id  TEXT PRIMARY KEY,
    enabled_at INTEGER NOT NULL, -- Unix milliseconds
    enabled_by TEXT NOT NULL     -- the admin's login
) STRICT;
