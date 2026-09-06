// 会话级路径收藏(持久化到 localStorage)。
export interface PathBookmark {
  name: string
  path: string
}

function k(sessionId: string) {
  return `tl.sftp-bookmarks.${sessionId}`
}

export function loadBookmarks(sessionId: string): PathBookmark[] {
  try {
    return JSON.parse(localStorage.getItem(k(sessionId)) || '[]')
  } catch {
    return []
  }
}

export function saveBookmarks(sessionId: string, list: PathBookmark[]) {
  localStorage.setItem(k(sessionId), JSON.stringify(list.slice(0, 50)))
}