// What has no answer yet must outlive the window, or the same wish could go out
// a second time as a new one. So it is stored first, and without room for it
// nothing is sent.
export function persist(key: string, value: unknown) {
  try {
    localStorage.setItem(key, JSON.stringify(value))
  } catch {
    throw Error('本机存不下这个请求，所以没有送出。填好的内容还在，腾出磁盘空间后再试')
  }
}
