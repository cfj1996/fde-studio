import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { AssetClient, AssetUploader, type AssetPolicy, type AssetRef } from '../index';

describe('AssetUploader (Mode R1 Direct-to-OSS, Mode R2 Staging + 60s Preview, Base64 Rejection)', () => {
  it('executes Mode R1 Direct-to-OSS presign -> direct PUT -> confirm and shows direct_final_bucket warning', async () => {
    const fetchCalls: Array<{ url: string; method: string }> = [];
    const mockFetch = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const method = init?.method ?? 'GET';
      fetchCalls.push({ url, method });

      if (url.endsWith('/api/v1/assets/presign')) {
        return new Response(
          JSON.stringify({
            assetId: 'ast-r1-001',
            mode: 'r1_direct_oss',
            uploadUrl: 'https://oss.biz.internal/mall-bucket/staging/hero.png?sig=abc',
            method: 'PUT',
            headers: { 'x-oss-acl': 'private' },
            objectKey: 'staging/mall/ws-mall/ast-r1-001.png',
            expiresAt: new Date(Date.now() + 300_000).toISOString(),
            directFinalBucket: true,
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }

      if (url.startsWith('https://oss.biz.internal/')) {
        return new Response(null, { status: 200 });
      }

      if (url.endsWith('/api/v1/assets/confirm')) {
        return new Response(
          JSON.stringify({
            assetId: 'ast-r1-001',
            mode: 'r1_direct_oss',
            provider: 'aliyun-oss',
            bucket: 'mall-bucket',
            objectKey: 'staging/mall/ws-mall/ast-r1-001.png',
            mime: 'image/png',
            sizeBytes: 128,
            sha256: 'deadbeef',
            workspaceId: 'ws-mall',
            namespace: 'mall',
            ownerId: 'u-1',
            directFinalBucket: true,
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }

      return new Response('Not found', { status: 404 });
    });

    const client = new AssetClient({ baseUrl: 'https://hub.internal', fetchImpl: mockFetch });
    const policy: AssetPolicy = {
      id: 'mall-main-r1',
      mode: 'r1_direct_oss',
      allowedMimes: ['image/png', 'image/jpeg'],
      maxSizeBytes: 5 * 1024 * 1024,
      maxCount: 4,
      directFinalBucket: true,
    };
    const onChange = vi.fn();

    render(
      <AssetUploader
        title="Product Main Image"
        policy={policy}
        workspaceId="ws-mall"
        namespace="mall"
        ownerId="u-1"
        assets={[]}
        assetClient={client}
        onChange={onChange}
      />,
    );

    expect(screen.getByText(/Direct Final Bucket Policy/i)).toBeInTheDocument();

    const fileInput = screen.getByLabelText('Upload asset for Product Main Image');
    const pngFile = new File(['fake-png-bytes'], 'hero.png', { type: 'image/png' });
    fireEvent.change(fileInput, { target: { files: [pngFile] } });

    await waitFor(() => {
      expect(onChange).toHaveBeenCalledTimes(1);
    });

    expect(fetchCalls.map((c) => `${c.method} ${c.url}`)).toEqual([
      'POST https://hub.internal/api/v1/assets/presign',
      'PUT https://oss.biz.internal/mall-bucket/staging/hero.png?sig=abc',
      'POST https://hub.internal/api/v1/assets/confirm',
    ]);

    const uploadedRefs = onChange.mock.calls[0][0] as AssetRef[];
    expect(uploadedRefs[0].assetId).toBe('ast-r1-001');
    expect(uploadedRefs[0].mode).toBe('r1_direct_oss');
  });

  it('executes Mode R2 staging upload and fetches a <=60s signed preview URL', async () => {
    const user = userEvent.setup();
    const mockFetch = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.endsWith('/api/v1/assets/upload')) {
        return new Response(
          JSON.stringify({
            assetId: 'ast-r2-999',
            mode: 'r2_hub_staging',
            objectKey: 'staging/store/ws-store/ast-r2-999.jpg',
            mime: 'image/jpeg',
            sizeBytes: 256,
            sha256: 'abc123',
            workspaceId: 'ws-store',
            namespace: 'store',
            ownerId: 'u-1',
            fileName: 'expiry-label.jpg',
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      if (url.endsWith('/api/v1/assets/ast-r2-999/preview')) {
        return new Response(
          JSON.stringify({
            assetId: 'ast-r2-999',
            previewUrl: 'https://hub.internal/signed-preview/ast-r2-999?exp=60',
            ttlSeconds: 60,
            expiresAt: new Date(Date.now() + 60_000).toISOString(),
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } },
        );
      }
      return new Response('Not found', { status: 404 });
    });

    const client = new AssetClient({ baseUrl: 'https://hub.internal', fetchImpl: mockFetch });
    const policy: AssetPolicy = {
      id: 'store-evidence-r2',
      mode: 'r2_hub_staging',
      allowedMimes: ['image/jpeg', 'image/png'],
      maxSizeBytes: 5 * 1024 * 1024,
      maxCount: 3,
    };

    const existingRef: AssetRef = {
      assetId: 'ast-r2-999',
      mode: 'r2_hub_staging',
      objectKey: 'staging/store/ws-store/ast-r2-999.jpg',
      mime: 'image/jpeg',
      sizeBytes: 256,
      sha256: 'abc123',
      workspaceId: 'ws-store',
      namespace: 'store',
      ownerId: 'u-1',
      fileName: 'expiry-label.jpg',
    };

    const onChange = vi.fn();
    render(
      <AssetUploader
        title="Evidence Photo"
        policy={policy}
        workspaceId="ws-store"
        namespace="store"
        ownerId="u-1"
        assets={[existingRef]}
        assetClient={client}
        onChange={onChange}
      />,
    );

    // Upload a second R2 file
    const fileInput = screen.getByLabelText('Upload asset for Evidence Photo');
    const jpgFile = new File(['jpeg-bytes'], 'damage.jpg', { type: 'image/jpeg' });
    fireEvent.change(fileInput, { target: { files: [jpgFile] } });

    await waitFor(() => {
      expect(onChange).toHaveBeenCalledTimes(1);
    });

    // Request <=60s signed preview URL
    await user.click(screen.getByRole('button', { name: /60s Preview/i }));
    await waitFor(() => {
      expect(screen.getByText(/signed-preview\/ast-r2-999/)).toBeInTheDocument();
      expect(screen.getByText(/≤60s signed/i)).toBeInTheDocument();
    });
  });

  it('strictly rejects disallowed MIME types and raw Base64 data URIs in DataModel', async () => {
    const onBase64Rejected = vi.fn();
    const policy: AssetPolicy = {
      id: 'store-r2',
      mode: 'r2_hub_staging',
      allowedMimes: ['image/jpeg'],
      maxSizeBytes: 1024 * 1024,
      maxCount: 3,
    };

    // Inject an illegal raw Base64 string into assets DataModel
    const illegalAssets = [
      {
        assetId: 'bad-1',
        mode: 'r2_hub_staging',
        objectKey: 'data:image/png;base64,iVBORw0KGgoAAAANSUhEUg==',
        mime: 'image/png',
        sizeBytes: 100,
        sha256: '0',
        workspaceId: 'ws-1',
        namespace: 'store',
        ownerId: 'u-1',
      },
    ] as AssetRef[];

    render(
      <AssetUploader
        title="Strict Asset Field"
        policy={policy}
        workspaceId="ws-1"
        namespace="store"
        ownerId="u-1"
        assets={illegalAssets}
        onBase64Rejected={onBase64Rejected}
      />,
    );

    expect(screen.getByText(/Raw Base64 Media Blob Rejected/i)).toBeInTheDocument();
    await waitFor(() => {
      expect(onBase64Rejected).toHaveBeenCalledTimes(1);
    });

    // Disallowed MIME upload is rejected client-side
    const fileInput = screen.getByLabelText('Upload asset for Strict Asset Field');
    const shellScript = new File(['#!/bin/sh'], 'evil.sh', { type: 'application/x-sh' });
    fireEvent.change(fileInput, { target: { files: [shellScript] } });

    await waitFor(() => {
      expect(screen.getByText(/MIME type "application\/x-sh" is not permitted/i)).toBeInTheDocument();
    });
  });
});
