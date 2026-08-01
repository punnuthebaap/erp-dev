-- R4 permissions: the timetable.

INSERT INTO permissions (code, module, action, description) VALUES
    ('timetable.read',   'timetable', 'read',   'View the timetable, bell schedules and the working week'),
    -- Editing the grid is a once-a-year act by whoever owns the academic
    -- calendar. Separate from .read because every teacher and parent reads it and
    -- almost nobody should change it.
    ('timetable.manage', 'timetable', 'manage', 'Edit bell schedules, the working week and timetable slots')
ON CONFLICT (code) DO UPDATE
    SET module = EXCLUDED.module,
        action = EXCLUDED.action,
        description = EXCLUDED.description;
