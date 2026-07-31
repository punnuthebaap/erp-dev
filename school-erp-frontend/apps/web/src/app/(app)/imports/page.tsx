'use client';

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import { IMPORT_SEQUENCE, type ImportEntity, type ImportUploadResponse } from '@erp/types';
import type { DownloadedFile } from '@erp/api-client';
import { saveFile } from '@erp/api-client/save-file';
import { Button, Card, EmptyState, PageHeader } from '@/components/ui';
import { api, getAccessToken } from '@/lib/api';
import { useSession } from '@/lib/session';

const API = process.env.NEXT_PUBLIC_API_URL ?? 'http://localhost:8080';

/**
 * Import wizard: pick what → upload → review → commit.
 *
 * The review step is not optional. The server creates every job as a dry run and
 * only writes when commit is called, so a school always sees what a file will do
 * before it does it.
 */
export default function ImportsPage() {
  const { can } = useSession();
  const queryClient = useQueryClient();

  const [entity, setEntity] = useState<ImportEntity>('classes');
  const [skipInvalid, setSkipInvalid] = useState(false);
  const [preview, setPreview] = useState<ImportUploadResponse | null>(null);
  const [downloading, setDownloading] = useState(false);
  const [downloadError, setDownloadError] = useState<string | null>(null);

  /**
   * Templates and error reports are authenticated GETs, so they are fetched with
   * the access token and saved from a blob. A plain link would navigate without
   * an Authorization header and come back 401 — the token lives in memory, not
   * in a cookie the browser would attach for us.
   */
  async function download(fetchFile: () => Promise<DownloadedFile>) {
    setDownloadError(null);
    setDownloading(true);
    try {
      saveFile(await fetchFile());
    } catch (err) {
      setDownloadError(err instanceof Error ? err.message : 'Download failed');
    } finally {
      setDownloading(false);
    }
  }

  const jobs = useQuery({
    queryKey: ['imports'],
    queryFn: () => api.imports.listJobs(),
  });

  const upload = useMutation({
    mutationFn: (file: File) =>
      api.imports.upload(
        API,
        getAccessToken() ?? '',
        file,
        entity,
        skipInvalid ? 'skip' : 'strict',
      ),
    onSuccess: (res) => {
      setPreview(res);
      void queryClient.invalidateQueries({ queryKey: ['imports'] });
    },
  });

  const commit = useMutation({
    mutationFn: (id: string) => api.imports.commit(id),
    onSuccess: (job) => {
      setPreview(null);
      void queryClient.invalidateQueries({ queryKey: ['imports'] });
      // Everything downstream may have changed.
      void queryClient.invalidateQueries({ queryKey: ['classes'] });
      void queryClient.invalidateQueries({ queryKey: ['students'] });
      void queryClient.invalidateQueries({ queryKey: ['staff'] });
      alert(`Imported ${job.imported_rows} of ${job.total_rows} rows.`);
    },
  });

  if (!can('import.execute') && !can('import.read')) {
    return <EmptyState title="You do not have access to data imports" />;
  }

  const canCommit =
    preview && (preview.job.invalid_rows === 0 || skipInvalid) && preview.job.valid_rows > 0;

  return (
    <>
      <PageHeader title="Import data" />

      <Card className="mb-4">
        <h2 className="font-medium">1. What are you importing?</h2>
        <p className="mt-1 mb-4 text-sm text-[var(--text-muted)]">
          Import in this order — students reference classes and sections by name, so those have to
          exist first.
        </p>

        <div className="grid gap-3 sm:grid-cols-3">
          {IMPORT_SEQUENCE.map((step, i) => (
            <button
              key={step.entity}
              type="button"
              onClick={() => {
                setEntity(step.entity);
                setPreview(null);
              }}
              className={`rounded-lg border p-3 text-left text-sm transition-colors ${
                entity === step.entity
                  ? 'border-brand-500 bg-brand-100/40'
                  : 'border-[var(--border)] hover:bg-[var(--surface-raised)]'
              }`}
            >
              <span className="font-medium">
                {i + 1}. {step.label}
              </span>
              <span className="mt-1 block text-xs text-[var(--text-muted)]">{step.hint}</span>
            </button>
          ))}
        </div>

        <button
          type="button"
          onClick={() => download(() => api.imports.downloadTemplate(entity))}
          disabled={downloading}
          className="mt-4 inline-block text-sm text-brand-600 underline disabled:opacity-60"
        >
          Download the {entity} template
        </button>
        {downloadError && (
          <p role="alert" className="mt-2 text-sm text-red-500">
            {downloadError}
          </p>
        )}
      </Card>

      {can('import.execute') && (
        <Card className="mb-4">
          <h2 className="font-medium">2. Upload the file</h2>
          <p className="mt-1 mb-4 text-sm text-[var(--text-muted)]">
            CSV or Excel, up to 5,000 rows. Nothing is saved yet — you will see a summary first.
          </p>

          <input
            type="file"
            accept=".csv,.xlsx"
            onChange={(e) => {
              const file = e.target.files?.[0];
              if (file) upload.mutate(file);
              e.target.value = '';
            }}
            className="block w-full text-sm file:mr-3 file:rounded-lg file:border-0 file:bg-brand-600 file:px-4 file:py-2 file:text-sm file:font-medium file:text-white"
          />

          <label className="mt-3 flex items-center gap-2 text-sm">
            <input
              type="checkbox"
              checked={skipInvalid}
              onChange={(e) => setSkipInvalid(e.target.checked)}
            />
            Import the valid rows and skip the ones with errors
          </label>

          {upload.isPending && (
            <p className="mt-3 text-sm text-[var(--text-muted)]">Checking your file…</p>
          )}
          {upload.error && (
            <p role="alert" className="mt-3 text-sm text-red-500">
              {upload.error.message}
            </p>
          )}
        </Card>
      )}

      {preview && (
        <Card className="mb-4">
          <h2 className="font-medium">3. Review</h2>
          <div className="mt-3 flex flex-wrap gap-6 text-sm">
            <Stat label="Rows found" value={preview.job.total_rows} />
            <Stat label="Ready to import" value={preview.job.valid_rows} tone="good" />
            <Stat
              label="With errors"
              value={preview.job.invalid_rows}
              tone={preview.job.invalid_rows > 0 ? 'bad' : undefined}
            />
          </div>

          {preview.job.invalid_rows > 0 && (
            <>
              <p className="mt-4 text-sm">
                Fix these rows in your file and upload again, or tick &ldquo;skip&rdquo; above to
                import only the good ones.
              </p>
              <div className="mt-3 max-h-72 overflow-auto rounded-lg border border-[var(--border)]">
                <table className="w-full text-sm">
                  <thead className="sticky top-0 border-b border-[var(--border)] bg-[var(--surface-raised)] text-left text-xs text-[var(--text-muted)]">
                    <tr>
                      <th className="px-3 py-2 font-medium">Row</th>
                      <th className="px-3 py-2 font-medium">Problem</th>
                    </tr>
                  </thead>
                  <tbody>
                    {preview.invalid_rows?.map((r) => (
                      <tr key={r.id} className="border-b border-[var(--border)] last:border-0">
                        <td className="px-3 py-2 align-top font-mono text-xs">{r.row_number}</td>
                        <td className="px-3 py-2">
                          {r.errors.map((e, i) => (
                            <div key={i}>
                              <span className="font-mono text-xs text-[var(--text-muted)]">
                                {e.column}
                              </span>{' '}
                              {e.message}
                            </div>
                          ))}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
              <button
                type="button"
                onClick={() => download(() => api.imports.downloadErrorCsv(preview.job.id))}
                disabled={downloading}
                className="mt-3 inline-block text-sm text-brand-600 underline disabled:opacity-60"
              >
                Download all errors as CSV
              </button>
            </>
          )}

          <div className="mt-4 flex gap-2">
            <Button
              disabled={!canCommit}
              loading={commit.isPending}
              onClick={() => commit.mutate(preview.job.id)}
            >
              Import {preview.job.valid_rows} rows
            </Button>
            <Button variant="ghost" onClick={() => setPreview(null)}>
              Cancel
            </Button>
          </div>
          {commit.error && (
            <p role="alert" className="mt-2 text-sm text-red-500">
              {commit.error.message}
            </p>
          )}
        </Card>
      )}

      <Card className="p-0">
        <h2 className="border-b border-[var(--border)] px-4 py-3 font-medium">Recent imports</h2>
        {jobs.data?.length === 0 && (
          <p className="px-4 py-6 text-sm text-[var(--text-muted)]">Nothing imported yet.</p>
        )}
        <div className="overflow-x-auto">
          <table className="w-full text-sm">
            <tbody>
              {jobs.data?.map((j) => (
                <tr key={j.id} className="border-b border-[var(--border)] last:border-0">
                  <td className="px-4 py-3">{j.original_filename}</td>
                  <td className="px-4 py-3 capitalize">{j.entity}</td>
                  <td className="px-4 py-3 capitalize">{j.status}</td>
                  <td className="px-4 py-3 text-[var(--text-muted)]">
                    {j.imported_rows}/{j.total_rows} imported
                    {j.invalid_rows > 0 && ` · ${j.invalid_rows} with errors`}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </Card>
    </>
  );
}

function Stat({ label, value, tone }: { label: string; value: number; tone?: 'good' | 'bad' }) {
  return (
    <div>
      <p className="text-xs text-[var(--text-muted)]">{label}</p>
      <p
        className={`text-xl font-semibold ${
          tone === 'good' ? 'text-emerald-600' : tone === 'bad' ? 'text-red-500' : ''
        }`}
      >
        {value}
      </p>
    </div>
  );
}
