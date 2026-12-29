import { Injectable, Logger } from '@nestjs/common';
import { ConfigService } from '@nestjs/config';
import { del, get, put } from '@vercel/blob';
import { randomUUID } from 'node:crypto';
import * as fs from 'node:fs/promises';
import * as os from 'node:os';
import * as path from 'node:path';
import { AppException } from '../../../common/errors/app.exception.js';

const MIME_TO_EXT: Record<string, string> = {
  'image/jpeg': '.jpg',
  'image/png': '.png',
  'image/webp': '.webp',
};

@Injectable()
export class LocalEvidenceStorageService {
  private readonly logger = new Logger(LocalEvidenceStorageService.name);
  private readonly driver: 'local' | 'vercel-blob';
  private readonly baseDir: string;

  constructor(config: ConfigService) {
    const rawDriver = (
      config.get<string>('storage.driver') || 'local'
    ).toLowerCase();
    this.driver = rawDriver === 'vercel-blob' ? 'vercel-blob' : 'local';

    const isVercel = Boolean(config.get<boolean>('isVercel'));
    const configuredPath =
      config.get<string>('storage.path') || './storage/evidence';

    if (
      this.driver === 'local' &&
      isVercel &&
      !path.isAbsolute(configuredPath)
    ) {
      this.baseDir = path.resolve(os.tmpdir(), 'solvio-evidence');
      this.logger.warn(
        `VERCEL=1 without BLOB_READ_WRITE_TOKEN/BLOB_STORE_ID; falling back to ephemeral ${this.baseDir} (connect private Vercel Blob for persistent evidence storage)`,
      );
    } else {
      this.baseDir = path.resolve(process.cwd(), configuredPath);
    }
  }

  private normalizeStorageKey(storageKey: string): string {
    const cleaned = storageKey.replace(/^\/+/, '');
    if (!cleaned || cleaned.includes('..') || cleaned.includes('\\')) {
      throw AppException.notFound('Evidence file not found');
    }
    return cleaned;
  }

  private resolveSafePath(storageKey: string): string {
    const targetPath = path.resolve(this.baseDir, storageKey);
    if (
      !targetPath.startsWith(this.baseDir + path.sep) &&
      targetPath !== this.baseDir
    ) {
      throw AppException.notFound('Evidence file not found');
    }
    return targetPath;
  }

  async save(
    caseId: string,
    mimeType: string,
    buffer: Buffer,
  ): Promise<string> {
    const ext = MIME_TO_EXT[mimeType] || '.bin';
    const storageKey = `${caseId}/${randomUUID()}${ext}`;

    if (this.driver === 'vercel-blob') {
      await put(storageKey, buffer, {
        access: 'private',
        contentType: mimeType,
        addRandomSuffix: false,
      });
      return storageKey;
    }

    const fullPath = this.resolveSafePath(storageKey);
    await fs.mkdir(path.dirname(fullPath), { recursive: true });
    await fs.writeFile(fullPath, buffer);
    return storageKey;
  }

  async read(storageKey: string): Promise<Buffer> {
    const normalizedKey = this.normalizeStorageKey(storageKey);

    if (this.driver === 'vercel-blob') {
      try {
        const result = await get(normalizedKey, {
          access: 'private',
          useCache: false,
        });
        if (!result || result.statusCode !== 200 || !result.stream) {
          throw AppException.notFound('Evidence file not found in storage');
        }
        return Buffer.from(await new Response(result.stream).arrayBuffer());
      } catch (err) {
        if (err instanceof AppException) {
          throw err;
        }
        throw AppException.notFound('Evidence file not found in storage');
      }
    }

    const fullPath = this.resolveSafePath(normalizedKey);
    try {
      return await fs.readFile(fullPath);
    } catch {
      throw AppException.notFound('Evidence file not found in storage');
    }
  }

  async deleteQuietly(storageKey: string): Promise<void> {
    try {
      const normalizedKey = this.normalizeStorageKey(storageKey);
      if (this.driver === 'vercel-blob') {
        await del(normalizedKey);
        return;
      }
      const fullPath = this.resolveSafePath(normalizedKey);
      await fs.unlink(fullPath);
    } catch {
      // Ignore cleanup errors
    }
  }
}
