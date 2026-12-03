-- DLNA (plan step 5): smart TVs, consoles, VLC and Kodi on the home network
-- browse and play chosen libraries without a VCRX app. DLNA has no sign-in,
-- so it is off until an admin turns it on and ticks the libraries it shares.
--
-- One row of settings. port NULL is the default from vcrx.yaml (dlna.port,
-- 3751). device_uuid is the server's UPnP identity: it must stay the same
-- across restarts, or every TV lists the server again as a new one.
CREATE TABLE dlna_settings (
    id          INTEGER PRIMARY KEY CHECK (id = 1),
    enabled     INTEGER NOT NULL DEFAULT 0 CHECK (enabled IN (0, 1)),
    port        INTEGER CHECK (port IS NULL OR port BETWEEN 1024 AND 65535),
    device_uuid TEXT NOT NULL,
    updated_at  INTEGER NOT NULL
);

-- The libraries DLNA shares. A library that is deleted stops being shared.
CREATE TABLE dlna_libraries (
    library_id INTEGER PRIMARY KEY REFERENCES libraries(id) ON DELETE CASCADE,
    shared_at  INTEGER NOT NULL
);
