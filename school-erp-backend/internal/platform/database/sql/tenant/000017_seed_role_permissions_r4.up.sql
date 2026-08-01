-- Default R4 grants. Insert-only, like every seed before it: a school that has
-- customised its roles keeps its edits when this runs. DO UPDATE here would
-- silently undo a school's decision the next time it deployed, which is exactly
-- the failure the per-school configurability rule exists to prevent.
--
-- Reading the timetable is close to universal — a parent checks which teacher
-- has their child on Thursday, a student checks what to pack. Editing it is not:
-- one clash entered in a hurry breaks a teacher's whole week, so it stays with
-- the roles that own the academic calendar.
INSERT INTO role_permissions (role_id, permission_code, scope)
SELECT r.id, v.code, v.scope
  FROM roles r
  JOIN (VALUES
        ('super_admin',  'timetable.read',   'school'),
        ('super_admin',  'timetable.manage', 'school'),
        ('admin',        'timetable.read',   'branch'),
        ('admin',        'timetable.manage', 'branch'),
        -- A teacher reads the whole branch grid, not just their own rows: they
        -- need to find a free room and to know who has the class before them.
        ('teacher',      'timetable.read',   'branch'),
        ('receptionist', 'timetable.read',   'branch'),
        -- Parents and students see their own section's timetable. 'own' scope,
        -- narrowed by the same join every other module uses for it.
        ('parent',       'timetable.read',   'own'),
        ('student',      'timetable.read',   'own')
       ) AS v(role_key, code, scope) ON v.role_key = r.key
ON CONFLICT (role_id, permission_code) DO NOTHING;
