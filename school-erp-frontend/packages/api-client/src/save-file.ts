import type { DownloadedFile } from './client';

/**
 * Prompt the browser to save a downloaded file.
 *
 * Split out from ApiClient because the client is shared with the Expo app,
 * where `document` does not exist and importing this would crash at module load.
 * Web screens import it explicitly; mobile never does.
 */
export function saveFile(file: DownloadedFile): void {
  if (typeof document === 'undefined') {
    throw new Error('saveFile is browser-only; on mobile, write the blob with expo-file-system');
  }

  const url = URL.createObjectURL(file.blob);
  try {
    const a = document.createElement('a');
    a.href = url;
    a.download = file.filename;
    // Firefox will not follow a click on an element that is not in the document.
    document.body.appendChild(a);
    a.click();
    a.remove();
  } finally {
    // Revoking immediately can cancel the download in some browsers, so give the
    // click a turn of the event loop first. The object URL would otherwise pin
    // the whole blob in memory for the life of the page.
    setTimeout(() => URL.revokeObjectURL(url), 0);
  }
}
