'use client';

import { useRouter } from 'next/navigation';
import { useEffect, useState } from 'react';
import type { SchoolChoice } from '@erp/types';
import { Button, Card, Field } from '@/components/ui';
import { SchoolChoiceRequiredError, useSession } from '@/lib/session';

export default function LoginPage() {
  const router = useRouter();
  const { login, status } = useSession();

  const [identifier, setIdentifier] = useState('');
  const [password, setPassword] = useState('');
  const [error, setError] = useState<string | null>(null);
  const [submitting, setSubmitting] = useState(false);
  // Set only when the server tells us the identifier is ambiguous. Until then
  // the form has no school field at all — the overwhelming majority of users
  // have exactly one school and should never be asked to name it.
  const [schools, setSchools] = useState<SchoolChoice[] | null>(null);

  useEffect(() => {
    if (status === 'authenticated') router.replace('/dashboard');
  }, [status, router]);

  async function attempt(schoolCode?: string) {
    setError(null);
    setSubmitting(true);
    try {
      await login(identifier.trim(), password, schoolCode);
      router.replace('/dashboard');
    } catch (err) {
      if (err instanceof SchoolChoiceRequiredError) {
        setSchools(err.schools);
        setError(err.message);
        return;
      }
      // Any other failure invalidates an in-progress school choice: the password
      // may have been corrected since, and the old list could name schools this
      // identifier no longer resolves to.
      setSchools(null);
      setError(err instanceof Error ? err.message : 'Sign in failed');
    } finally {
      setSubmitting(false);
    }
  }

  async function onSubmit(e: React.FormEvent) {
    e.preventDefault();
    await attempt();
  }

  return (
    <main className="grid min-h-dvh place-items-center px-4">
      <Card className="w-full max-w-sm">
        <h1 className="text-lg font-semibold">Sign in</h1>
        <p className="mt-1 mb-6 text-sm text-[var(--text-muted)]">
          Use your registered email or mobile number.
        </p>

        <form onSubmit={onSubmit} className="flex flex-col gap-4">
          <Field
            label="Email or mobile"
            name="identifier"
            autoComplete="username"
            required
            value={identifier}
            onChange={(e) => setIdentifier(e.target.value)}
          />
          <Field
            label="Password"
            name="password"
            type="password"
            autoComplete="current-password"
            required
            minLength={8}
            value={password}
            onChange={(e) => setPassword(e.target.value)}
          />

          {error && (
            <p role="alert" className="text-sm text-red-500">
              {error}
            </p>
          )}

          {schools && schools.length > 0 && (
            <div className="flex flex-col gap-2">
              <p className="text-sm font-medium">Choose your school</p>
              {schools.map((s) => (
                <Button
                  key={s.code}
                  type="button"
                  variant="ghost"
                  disabled={submitting}
                  onClick={() => attempt(s.code)}
                >
                  {s.name}
                </Button>
              ))}
            </div>
          )}

          <Button type="submit" loading={submitting}>
            Sign in
          </Button>
        </form>
      </Card>
    </main>
  );
}
