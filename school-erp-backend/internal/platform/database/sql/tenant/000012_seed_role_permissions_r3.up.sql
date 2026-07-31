-- Default R3 grants. Insert-only, so a school that has customised its roles
-- keeps its edits when this runs.

INSERT INTO role_permissions (role_id, permission_code, scope)
SELECT r.id, p.code, p.scope
FROM roles r
JOIN (VALUES
    ('super_admin', 'fee.read',    'school'),
    ('super_admin', 'fee.manage',  'school'),
    ('super_admin', 'fee.collect', 'school'),
    ('super_admin', 'fee.waive',   'school'),
    ('super_admin', 'ledger.read', 'school'),
    ('super_admin', 'ledger.post', 'school'),

    ('admin', 'fee.read',    'branch'),
    ('admin', 'fee.manage',  'branch'),
    ('admin', 'fee.collect', 'branch'),
    ('admin', 'fee.waive',   'branch'),
    ('admin', 'ledger.read', 'branch'),

    -- The accountant runs the fee counter. They collect and they read the
    -- ledger, but they do not design the fee structure and they do not decide
    -- who gets a discount — those are the owner's calls, and separating them is
    -- the entire point of having four fee permissions instead of one.
    --
    -- ledger.post is withheld deliberately: an accountant who can post a free
    -- journal entry can move money between any two accounts without a receipt.
    ('accountant', 'fee.read',    'branch'),
    ('accountant', 'fee.collect', 'branch'),
    ('accountant', 'ledger.read', 'branch'),

    -- Reception answers "how much is due" at the gate and on the phone all day.
    -- Read-only: taking money is the accountant's job and leaves a receipt.
    ('receptionist', 'fee.read', 'branch'),

    -- Parents and students see their own dues and receipts, and nothing else.
    -- 'own' resolves through guardians.user_id / students.user_id — which is
    -- what R3 stage 1 existed to make real.
    ('parent',  'fee.read', 'own'),
    ('student', 'fee.read', 'own')

    -- Teachers and librarians get nothing here. A teacher who can see which
    -- families are behind on fees is a pastoral problem, not a feature.
) AS p(role_key, code, scope) ON p.role_key = r.key
ON CONFLICT (role_id, permission_code) DO NOTHING;
