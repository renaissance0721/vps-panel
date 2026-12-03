export type CategoryColorSpec = {
  color: string
  borderColor: string
  textColor: string
  dotColor: string
}

const CATEGORY_PALETTE: CategoryColorSpec[] = [
  { color: '#eef5ff', borderColor: '#cfe0ff', textColor: '#2b5da8', dotColor: '#6aa1ff' },
  { color: '#edf9f1', borderColor: '#c5ebd2', textColor: '#226b40', dotColor: '#56c281' },
  { color: '#fff6e8', borderColor: '#f5dcb3', textColor: '#8f5a12', dotColor: '#e5a94c' },
  { color: '#f4f0ff', borderColor: '#dcd0ff', textColor: '#5b3fa6', dotColor: '#9b7ef0' },
  { color: '#fff0f5', borderColor: '#f7cddb', textColor: '#a2325b', dotColor: '#e87ca4' },
  { color: '#ecfafb', borderColor: '#bceaf0', textColor: '#186b75', dotColor: '#50bcc9' },
  { color: '#eef2ff', borderColor: '#cfd8ff', textColor: '#3949a3', dotColor: '#7689e8' },
  { color: '#fff2ee', borderColor: '#f7d4c8', textColor: '#a34324', dotColor: '#eb8968' },
]

export function categoryColorSpec(id: number): CategoryColorSpec {
  const index = Math.abs(Math.trunc(id)) % CATEGORY_PALETTE.length
  return CATEGORY_PALETTE[index]
}

export function categoryTagColor(id: number) {
  const spec = categoryColorSpec(id)
  return {
    color: spec.color,
    borderColor: spec.borderColor,
    textColor: spec.textColor,
  }
}
