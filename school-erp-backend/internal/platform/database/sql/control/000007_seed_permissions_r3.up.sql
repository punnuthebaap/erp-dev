-- R3 permissions: fees and the ledger.

INSERT INTO permissions (code, module, action, description) VALUES
    ('fee.read',    'fees', 'read',    'View fee structures, assignments and dues'),
    -- Designing the fee structure is the school owner's decision, not the front
    -- desk's. Separate from .collect because the person who takes money at the
    -- counter must not be able to change what is owed.
    ('fee.manage',  'fees', 'manage',  'Create fee heads, terms and structures, and assign them'),
    ('fee.collect', 'fees', 'collect', 'Take a payment and issue a receipt'),
    -- Waiving is giving away the school's money. It is the one fee action a
    -- principal usually wants to hold personally, so it is never implied.
    ('fee.waive',   'fees', 'waive',   'Grant a concession or waiver'),

    ('ledger.read', 'ledger', 'read',   'View the ledger, passbook and account balances'),
    -- Posting a manual journal entry bypasses every fee workflow. It exists for
    -- opening balances and corrections an accountant genuinely needs, and it is
    -- deliberately not given to anyone by default.
    ('ledger.post', 'ledger', 'post',   'Post a manual journal entry or a reversal')
ON CONFLICT (code) DO UPDATE
    SET module = EXCLUDED.module,
        action = EXCLUDED.action,
        description = EXCLUDED.description;
