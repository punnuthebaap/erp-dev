-- R0 permission catalogue. Each later module appends its own rows in its own
-- migration; nothing is ever deleted, only marked unused, so existing role
-- grants never dangle.

INSERT INTO permissions (code, module, action, description) VALUES
    ('tenant.read',        'tenant', 'read',   'View school and branch configuration'),
    ('tenant.manage',      'tenant', 'manage', 'Create and modify schools and branches'),
    ('user.read',          'user',   'read',   'View users'),
    ('user.manage',        'user',   'manage', 'Create, edit, suspend users'),
    ('role.read',          'role',   'read',   'View roles and permissions'),
    ('role.manage',        'role',   'manage', 'Create and edit roles and their permissions'),
    ('settings.read',      'settings','read',  'View system settings'),
    ('settings.manage',    'settings','manage','Change system settings'),
    ('audit.read',         'audit',  'read',   'View the audit log')
ON CONFLICT (code) DO UPDATE
    SET module = EXCLUDED.module,
        action = EXCLUDED.action,
        description = EXCLUDED.description;
