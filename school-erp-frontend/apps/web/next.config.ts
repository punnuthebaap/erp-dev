import type { NextConfig } from 'next';

const config: NextConfig = {
  reactStrictMode: true,
  // Standalone output is what makes "no Vercel lock-in" true: `next build`
  // produces a self-contained node server we run in the same Docker image
  // pipeline as the Go API, on a VPS at Stage D and on ECS at Stage S.
  output: 'standalone',
  // Workspace packages ship as TypeScript source, not built dist.
  transpilePackages: ['@erp/types', '@erp/api-client'],
  poweredByHeader: false,
  async headers() {
    return [
      {
        source: '/:path*',
        headers: [
          { key: 'X-Frame-Options', value: 'DENY' },
          { key: 'X-Content-Type-Options', value: 'nosniff' },
          { key: 'Referrer-Policy', value: 'strict-origin-when-cross-origin' },
        ],
      },
    ];
  },
};

export default config;
