import type { FileItem, Snapshot } from "./api";

const pageSize = 256;

// Guarantee: 差量只复制修改过的分块，已发布的列表仍可独立读取。
export class FileRows {
  readonly length: number;
  private readonly pages: FileItem[][];

  private constructor(length: number, pages: FileItem[][]) {
    this.length = length;
    this.pages = pages;
  }

  static from(files: FileItem[]): FileRows {
    if (files.length <= pageSize) return new FileRows(files.length, [files]);
    const pages = [];
    for (let start = 0; start < files.length; start += pageSize) {
      pages.push(files.slice(start, start + pageSize));
    }
    return new FileRows(files.length, pages);
  }

  at(index: number): FileItem | undefined {
    return this.pages[Math.floor(index / pageSize)]?.[index % pageSize];
  }

  slice(start: number, end: number): FileItem[] {
    end = Math.min(end, this.length);
    if (start >= end) return [];
    const page = this.pages[Math.floor(start / pageSize)];
    const offset = start % pageSize;
    if (offset + end - start <= page.length) return page.slice(offset, offset + end - start);
    const rows = page.slice(offset);
    for (let index = start + rows.length; index < end; index++) rows.push(this.at(index)!);
    return rows;
  }

  findIndex(predicate: (file: FileItem) => boolean): number {
    for (let i = 0; i < this.pages.length; i++) {
      const offset = this.pages[i].findIndex(predicate);
      if (offset !== -1) return i * pageSize + offset;
    }
    return -1;
  }

  withUpdates(updates: NonNullable<Snapshot["fileUpdates"]>): FileRows | null {
    if (!updates.length) return this;
    const pages = this.pages.slice();
    for (const { index, file } of updates) {
      if (!Number.isInteger(index) || index < 0 || index >= this.length) return null;
      const page = Math.floor(index / pageSize);
      if (pages[page] === this.pages[page]) pages[page] = this.pages[page].slice();
      pages[page][index % pageSize] = file;
    }
    return new FileRows(this.length, pages);
  }
}
