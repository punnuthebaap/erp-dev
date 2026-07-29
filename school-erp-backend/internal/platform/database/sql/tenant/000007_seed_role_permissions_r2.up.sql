-- Default R2 grants. Insert-only, so a school that has customised its roles keeps
-- its edits when this runs.

INSERT INTO role_permissions (role_id, permission_code, scope)
SELECT r.id, p.code, p.scope
FROM roles r
JOIN (VALUES
    ('super_admin', 'attendance.read',       'school'),
    ('super_admin', 'attendance.mark',       'school'),
    ('super_admin', 'attendance.report',     'school'),
    ('super_admin', 'staff_attendance.read', 'school'),
    ('super_admin', 'staff_attendance.mark', 'school'),
    ('super_admin', 'calendar.read',         'school'),
    ('super_admin', 'calendar.manage',       'school'),
    ('super_admin', 'notice.read',           'school'),
    ('super_admin', 'notice.manage',         'school'),
    ('super_admin', 'notice.publish',        'school'),

    ('admin', 'attendance.read',       'branch'),
    ('admin', 'attendance.mark',       'branch'),
    ('admin', 'attendance.report',     'branch'),
    ('admin', 'staff_attendance.read', 'branch'),
    ('admin', 'staff_attendance.mark', 'branch'),
    ('admin', 'calendar.read',         'branch'),
    ('admin', 'calendar.manage',       'branch'),
    ('admin', 'notice.read',           'branch'),
    ('admin', 'notice.manage',         'branch'),
    ('admin', 'notice.publish',        'branch'),

    -- Teacher: 'own' on mark is load-bearing. It resolves to "the sections I am
    -- class teacher of, plus the ones I teach a subject in" — not to the whole
    -- campus. A branch-scoped grant here would let any teacher rewrite any
    -- section's register, which is the single most abusable write in the product.
    --
    -- attendance.read stays 'own' for the same reason; a teacher who needs
    -- campus-wide visibility gets attendance.report added to their role.
    ('teacher', 'attendance.read',   'own'),
    ('teacher', 'attendance.mark',   'own'),
    ('teacher', 'calendar.read',     'branch'),
    ('teacher', 'notice.read',       'branch'),
    ('teacher', 'notice.manage',     'own'),

    -- Accountant: attendance drives payroll (R4) and defaulter follow-up (R3).
    ('accountant', 'staff_attendance.read', 'branch'),
    ('accountant', 'attendance.report',     'branch'),
    ('accountant', 'calendar.read',         'branch'),
    ('accountant', 'notice.read',           'branch'),

    -- Receptionist: fields the "why was my child marked absent" calls, and is who
    -- actually takes staff attendance at the gate in most schools.
    ('receptionist', 'attendance.read',       'branch'),
    ('receptionist', 'staff_attendance.read', 'branch'),
    ('receptionist', 'staff_attendance.mark', 'branch'),
    ('receptionist', 'calendar.read',         'branch'),
    ('receptionist', 'notice.read',           'branch'),

    ('librarian', 'calendar.read', 'branch'),
    ('librarian', 'notice.read',   'branch'),

    ('student', 'attendance.read', 'own'),
    ('student', 'calendar.read',   'branch'),
    ('student', 'notice.read',     'own'),

    ('parent', 'attendance.read', 'own'),
    ('parent', 'calendar.read',   'branch'),
    ('parent', 'notice.read',     'own')
) AS p(role_key, code, scope) ON p.role_key = r.key
ON CONFLICT (role_id, permission_code) DO NOTHING;
