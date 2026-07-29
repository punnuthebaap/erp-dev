-- R2 permissions: attendance, the school calendar and the notice board.

INSERT INTO permissions (code, module, action, description) VALUES
    ('attendance.read',   'attendance', 'read',   'View attendance registers'),
    -- Separate from .read because marking is a claim about a child being in a
    -- room, and it is the record a school gets sued over. Teachers mark; the
    -- accounts office reads.
    ('attendance.mark',   'attendance', 'mark',   'Take and correct student attendance'),
    ('attendance.report', 'attendance', 'report', 'View attendance summaries across sections'),

    ('staff_attendance.read', 'attendance', 'read', 'View staff attendance'),
    ('staff_attendance.mark', 'attendance', 'mark', 'Take and correct staff attendance'),

    ('calendar.read',   'calendar', 'read',   'View holidays and the school calendar'),
    ('calendar.manage', 'calendar', 'manage', 'Declare holidays and set the working week'),

    ('notice.read',    'notice', 'read',    'View notices addressed to you'),
    ('notice.manage',  'notice', 'manage',  'Draft and edit notices'),
    -- Publishing fans a notice out to every parent's phone. It is irreversible in
    -- the only way that matters, so it is not implied by notice.manage.
    ('notice.publish', 'notice', 'publish', 'Publish a notice and send it out')
ON CONFLICT (code) DO UPDATE
    SET module = EXCLUDED.module,
        action = EXCLUDED.action,
        description = EXCLUDED.description;
