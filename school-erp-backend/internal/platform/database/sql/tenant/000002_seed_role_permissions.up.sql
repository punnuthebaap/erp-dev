-- Default grants for the R0 permission set. Schools can clone and tweak these
-- from the Roles & Permissions screen; re-running this migration never clobbers
-- a school's edits because it only inserts, never updates.

INSERT INTO role_permissions (role_id, permission_code, scope)
SELECT r.id, p.code, p.scope
FROM roles r
JOIN (VALUES
    ('super_admin', 'tenant.read',     'school'),
    ('super_admin', 'tenant.manage',   'school'),
    ('super_admin', 'user.read',       'school'),
    ('super_admin', 'user.manage',     'school'),
    ('super_admin', 'role.read',       'school'),
    ('super_admin', 'role.manage',     'school'),
    ('super_admin', 'settings.read',   'school'),
    ('super_admin', 'settings.manage', 'school'),
    ('super_admin', 'audit.read',      'school'),

    ('admin',       'tenant.read',     'branch'),
    ('admin',       'user.read',       'branch'),
    ('admin',       'user.manage',     'branch'),
    ('admin',       'role.read',       'branch'),
    ('admin',       'settings.read',   'branch'),
    ('admin',       'settings.manage', 'branch'),
    ('admin',       'audit.read',      'branch'),

    ('accountant',  'tenant.read',     'branch'),
    ('accountant',  'settings.read',   'branch'),

    ('teacher',     'tenant.read',     'branch'),
    ('receptionist','tenant.read',     'branch'),
    ('receptionist','user.read',       'branch'),
    ('librarian',   'tenant.read',     'branch'),

    ('student',     'tenant.read',     'own'),
    ('parent',      'tenant.read',     'own')
) AS p(role_key, code, scope) ON p.role_key = r.key
ON CONFLICT (role_id, permission_code) DO NOTHING;
