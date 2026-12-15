import ReactMarkdown from 'react-markdown'
import remarkGfm from 'remark-gfm'

export default function NowMarkdown({ text }: { text: string }) {
  return <ReactMarkdown remarkPlugins={[remarkGfm]}>{text}</ReactMarkdown>
}
