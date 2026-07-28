-- Tenant schema: one per school. Branch is the sub-division inside it.
-- Every table that carries branch_id gets an RLS policy so a forgotten WHERE
-- clause cannot cross branches.

CREATE TABLE IF NOT EXISTS branches (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name       text        NOT NULL,
    code       text        NOT NULL UNIQUE,
    address    text,
    city       text,
    state      text,
    pincode    text,
    phone      text,
    email      text,
    is_primary boolean     NOT NULL DEFAULT false,
    is_active  boolean     NOT NULL DEFAULT true,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

-- Roles are per-school and editable — the brochure ships a Roles & Permissions
-- screen, which rules out compile-time policy files.
CREATE TABLE IF NOT EXISTS roles (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    key         text        NOT NULL UNIQUE,
    name        text        NOT NULL,
    description text,
    is_system   boolean     NOT NULL DEFAULT false,  -- system roles cannot be deleted
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);

-- scope answers "how much can this role see", enforced alongside the permission:
--   own    -> only rows belonging to the user (a parent's own children)
--   branch -> rows in the user's branch
--   school -> every branch in this school
CREATE TABLE IF NOT EXISTS role_permissions (
    role_id         uuid NOT NULL REFERENCES roles(id) ON DELETE CASCADE,
    permission_code text NOT NULL,
    scope           text NOT NULL DEFAULT 'branch'
                    CHECK (scope IN ('own', 'branch', 'school')),
    PRIMARY KEY (role_id, permission_code)
);

CREATE TABLE IF NOT EXISTS settings (
    key        text PRIMARY KEY,
    value      jsonb       NOT NULL DEFAULT '{}'::jsonb,
    branch_id  uuid REFERENCES branches(id) ON DELETE CASCADE,
    updated_at timestamptz NOT NULL DEFAULT now()
);

-- Helper used by every RLS policy from R1 onward.
CREATE OR REPLACE FUNCTION current_branch_scope() RETURNS text
LANGUAGE sql STABLE AS $$
    SELECT COALESCE(NULLIF(current_setting('app.branch_scope', true), ''), 'school')
$$;

-- Seed the 8 roles from the brochure. Permissions are attached in 000002.
INSERT INTO roles (key, name, description, is_system) VALUES
    ('super_admin',  'Super Admin',  'Full access across every branch of this school', true),
    ('admin',        'Admin',        'Branch administration',                          true),
    ('teacher',      'Teacher',      'Teaching staff',                                 true),
    ('accountant',   'Accountant',   'Fees, income, expense, payroll',                 true),
    ('receptionist', 'Receptionist', 'Front desk, enquiries, visitor log',             true),
    ('librarian',    'Librarian',    'Library circulation',                            true),
    ('student',      'Student',      'Student self-service',                           true),
    ('parent',       'Parent',       'Parent/guardian self-service',                   true)
ON CONFLICT (key) DO NOTHING;
