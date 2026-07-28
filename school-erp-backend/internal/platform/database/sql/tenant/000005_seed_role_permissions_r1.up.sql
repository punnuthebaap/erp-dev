-- Default R1 grants. Insert-only, so a school that has customised its roles keeps
-- its edits when this runs.
--
-- Scope reminder: own = only your own records, branch = your campus,
-- school = every branch.

INSERT INTO role_permissions (role_id, permission_code, scope)
SELECT r.id, p.code, p.scope
FROM roles r
JOIN (VALUES
    -- Super Admin: everything, across every branch.
    ('super_admin', 'session.read',      'school'),
    ('super_admin', 'session.manage',    'school'),
    ('super_admin', 'academics.read',    'school'),
    ('super_admin', 'academics.manage',  'school'),
    ('super_admin', 'academics.promote', 'school'),
    ('super_admin', 'student.read',      'school'),
    ('super_admin', 'student.manage',    'school'),
    ('super_admin', 'student.delete',    'school'),
    ('super_admin', 'staff.read',        'school'),
    ('super_admin', 'staff.manage',      'school'),
    ('super_admin', 'guardian.read',     'school'),
    ('super_admin', 'guardian.manage',   'school'),
    ('super_admin', 'import.read',       'school'),
    ('super_admin', 'import.execute',    'school'),

    -- Admin: runs their branch. No student.delete — removing a child's record
    -- outright is a Super Admin decision; Admin marks them transferred/left.
    ('admin', 'session.read',      'branch'),
    ('admin', 'academics.read',    'branch'),
    ('admin', 'academics.manage',  'branch'),
    ('admin', 'academics.promote', 'branch'),
    ('admin', 'student.read',      'branch'),
    ('admin', 'student.manage',    'branch'),
    ('admin', 'staff.read',        'branch'),
    ('admin', 'staff.manage',      'branch'),
    ('admin', 'guardian.read',     'branch'),
    ('admin', 'guardian.manage',   'branch'),
    ('admin', 'import.read',       'branch'),
    ('admin', 'import.execute',    'branch'),

    -- Teacher: reads the roster they teach, edits nothing structural.
    ('teacher', 'session.read',   'branch'),
    ('teacher', 'academics.read', 'branch'),
    ('teacher', 'student.read',   'branch'),
    ('teacher', 'guardian.read',  'branch'),

    -- Accountant: needs student identity to raise and reconcile fees (R3).
    ('accountant', 'session.read',  'branch'),
    ('accountant', 'student.read',  'branch'),
    ('accountant', 'guardian.read', 'branch'),
    ('accountant', 'staff.read',    'branch'),

    -- Receptionist: front desk — admissions intake and enquiry handling.
    ('receptionist', 'session.read',    'branch'),
    ('receptionist', 'academics.read',  'branch'),
    ('receptionist', 'student.read',    'branch'),
    ('receptionist', 'student.manage',  'branch'),
    ('receptionist', 'guardian.read',   'branch'),
    ('receptionist', 'guardian.manage', 'branch'),

    -- Librarian: identity only, to issue books against a student.
    ('librarian', 'student.read', 'branch'),
    ('librarian', 'staff.read',   'branch'),

    -- Student and Parent see their own records only. 'own' scope is enforced by
    -- the repository layer, which narrows every query to the signed-in user's
    -- student_id (or, for a parent, their children's).
    ('student', 'session.read',   'own'),
    ('student', 'academics.read', 'own'),
    ('student', 'student.read',   'own'),

    ('parent', 'session.read',   'own'),
    ('parent', 'academics.read', 'own'),
    ('parent', 'student.read',   'own'),
    ('parent', 'guardian.read',  'own')
) AS p(role_key, code, scope) ON p.role_key = r.key
ON CONFLICT (role_id, permission_code) DO NOTHING;
