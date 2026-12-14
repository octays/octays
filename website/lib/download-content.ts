import { site } from '@/lib/seo';

export type Platform = 'macos' | 'windows' | 'linux';

export type FileKind = 'dmg' | 'zip' | 'exe' | 'deb' | 'targz';

export type DownloadFile = {
  /** Versioned filename on the GitHub release. */
  url: string;
  key: string;
  label: string;
  /** The file extension, shown as a badge before the label. */
  ext: string;
  /** The architecture or CPU family, shown at the end of the row. */
  kind: string;
};

export type DownloadGroup = {
  platform: string;
  icon: Platform;
  files: DownloadFile[];
};

export type DownloadContent = {
  title: string;
  description: string;
  platformLabels: Record<Platform, string>;
  requirement: string;
  sourceNote: string;
  sourceLabel: string;
  install: string;
};

const kinds: Record<FileKind, { ext: string; en: string; zh: string }> = {
  dmg: { ext: '.dmg', en: 'Disk image', zh: '磁盘映像' },
  zip: { ext: '.zip', en: 'Zip', zh: 'Zip' },
  exe: { ext: '.exe', en: 'Installer', zh: '安装程序' },
  deb: { ext: '.deb', en: 'Debian package', zh: 'Debian 包' },
  targz: { ext: '.tar.gz', en: 'Tarball', zh: '压缩包' },
};

const portable = { en: 'Portable zip', zh: '便携版 Zip' };

/** One line per package a release can contain, in the order the page shows it. */
const catalog: {
  key: string;
  platform: Platform;
  kind: FileKind;
  arch: 'arm64' | 'amd64';
  /** Replaces the kind's name when the file is more specific than its format. */
  label?: { en: string; zh: string };
}[] = [
  { key: 'octays-darwin-arm64.dmg', platform: 'macos', kind: 'dmg', arch: 'arm64' },
  { key: 'octays-darwin-amd64.dmg', platform: 'macos', kind: 'dmg', arch: 'amd64' },
  { key: 'octays-darwin-arm64.zip', platform: 'macos', kind: 'zip', arch: 'arm64' },
  { key: 'octays-darwin-amd64.zip', platform: 'macos', kind: 'zip', arch: 'amd64' },
  { key: 'octays-windows-amd64-setup.exe', platform: 'windows', kind: 'exe', arch: 'amd64' },
  { key: 'octays-windows-arm64-setup.exe', platform: 'windows', kind: 'exe', arch: 'arm64' },
  { key: 'octays-windows-amd64.zip', platform: 'windows', kind: 'zip', arch: 'amd64', label: portable },
  { key: 'octays-windows-arm64.zip', platform: 'windows', kind: 'zip', arch: 'arm64', label: portable },
  { key: 'octays_amd64.deb', platform: 'linux', kind: 'deb', arch: 'amd64' },
  { key: 'octays_arm64.deb', platform: 'linux', kind: 'deb', arch: 'arm64' },
  { key: 'octays-linux-amd64.tar.gz', platform: 'linux', kind: 'targz', arch: 'amd64' },
  { key: 'octays-linux-arm64.tar.gz', platform: 'linux', kind: 'targz', arch: 'arm64' },
];

const archLabel = (platform: Platform, arch: 'arm64' | 'amd64'): string => {
  if (platform === 'macos') return arch === 'arm64' ? 'Apple silicon' : 'Intel';
  return arch === 'arm64' ? 'arm64' : 'x64';
};

export const download: Record<'en' | 'zh', DownloadContent> = {
  en: {
    title: 'Download Octays',
    description:
      'Packages for macOS, Windows and Linux, from GitHub Releases.',
    platformLabels: { macos: 'macOS', windows: 'Windows', linux: 'Linux' },
    requirement: 'Windows packages need Windows 10 or Windows Server 2016 or later.',
    sourceNote: 'The release, its notes and its checksums live on',
    sourceLabel: 'GitHub Releases',
    install: 'Installation notes',
  },
  zh: {
    title: '下载 Octays',
    description: 'macOS、Windows 和 Linux 安装包，由 GitHub Releases 提供下载。',
    platformLabels: { macos: 'macOS', windows: 'Windows', linux: 'Linux' },
    requirement: 'Windows 安装包需要 Windows 10 或 Windows Server 2016 及更高版本。',
    sourceNote: '版本本身、更新说明和校验文件都在',
    sourceLabel: 'GitHub Releases',
    install: '安装说明',
  },
};

export async function downloadGroups(lang: 'en' | 'zh'): Promise<DownloadGroup[]> {
  let release: { tag_name: string; assets: { name: string }[] };
  try {
    const response = await fetch(`${site.releaseAPI}/latest`, {
      headers: { Accept: 'application/vnd.github+json' },
      cache: 'force-cache',
      signal: AbortSignal.timeout(5000),
    });
    if (!response.ok) return [];
    release = await response.json();
  } catch {
    // The release page link is available even when the API is offline.
    return [];
  }
  if (!/^v\d+\.\d+\.\d+$/.test(release.tag_name) || !Array.isArray(release.assets)) return [];
  const names = new Set(release.assets.map((asset) => asset.name));
  const version = release.tag_name.slice(1);
  const groups: DownloadGroup[] = [];
  for (const entry of catalog) {
    const name = entry.key.replace(/^octays([-_])/, `octays$1${version}$1`);
    if (!names.has(name)) continue;
    const kind = kinds[entry.kind];
    const file: DownloadFile = {
      key: name,
      url: `${site.releases}/download/${release.tag_name}/${name}`,
      label: entry.label?.[lang] ?? kind[lang],
      ext: kind.ext,
      kind: archLabel(entry.platform, entry.arch),
    };
    const group = groups.find((candidate) => candidate.icon === entry.platform);
    if (group) group.files.push(file);
    else groups.push({ platform: download[lang].platformLabels[entry.platform], icon: entry.platform, files: [file] });
  }

  return groups;
}

/** Resolve a file to its GitHub release URL; the page never builds URLs itself. */
export function downloadHref(file: DownloadFile): string {
  return file.url;
}
