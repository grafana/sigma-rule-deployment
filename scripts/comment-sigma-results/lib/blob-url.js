export function buildBlobUrl(repoUrl, headRef, filePath) {
  const encodedPath = filePath.split('/').map(encodeURIComponent).join('/');
  return `${repoUrl}/blob/${headRef}/${encodedPath}`;
}
