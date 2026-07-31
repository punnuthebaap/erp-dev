export { ApiClient } from './client';
export type {
  ClientOptions,
  DownloadedFile,
  Paginated,
  RequestOptions,
  TokenStore,
} from './client';
export { ApiError } from './errors';
export { createApi, auth, tenant, platform } from './endpoints';
export type { Api } from './endpoints';

// saveFile is deliberately NOT re-exported here. It touches `document`, and the
// Expo app imports this barrel — pulling it in makes the mobile typecheck fail
// with "Cannot find name 'document'", because React Native has no DOM lib.
// Web screens import it from '@erp/api-client/save-file' instead.
