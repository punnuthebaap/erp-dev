-- R1 permissions: academic core + the bulk import engine.
-- Codes are additive and never deleted, so existing role grants cannot dangle.

INSERT INTO permissions (code, module, action, description) VALUES
    ('session.read',    'session',  'read',   'View academic sessions'),
    ('session.manage',  'session',  'manage', 'Create and activate academic sessions'),

    ('academics.read',   'academics', 'read',   'View classes, sections and subjects'),
    ('academics.manage', 'academics', 'manage', 'Create and edit classes, sections and subjects'),
    ('academics.promote','academics', 'promote','Promote students to the next session'),

    ('student.read',    'student', 'read',   'View student records'),
    ('student.manage',  'student', 'manage', 'Admit, edit and transfer students'),
    ('student.delete',  'student', 'delete', 'Permanently remove a student record'),

    ('staff.read',      'staff',   'read',   'View staff records'),
    ('staff.manage',    'staff',   'manage', 'Add and edit staff records'),

    ('guardian.read',   'guardian','read',   'View guardian details'),
    ('guardian.manage', 'guardian','manage', 'Add and edit guardians'),

    -- Import can rewrite an entire roll in one call, so it is its own permission
    -- rather than being implied by student.manage.
    ('import.read',     'import',  'read',   'View import history and results'),
    ('import.execute',  'import',  'execute','Upload and commit bulk data imports')
ON CONFLICT (code) DO UPDATE
    SET module = EXCLUDED.module,
        action = EXCLUDED.action,
        description = EXCLUDED.description;
