// "/" goes to the English docs; Portuguese is one click away in the language
// menu. The site is static, so a script redirects and the links cover no-JS.
const base = process.env.NEXT_PUBLIC_BASE_PATH ?? '';
const go = `location.replace('${base}/en')`;

export default function Root() {
  return (
    <>
      <script dangerouslySetInnerHTML={{ __html: go }} />
      <p style={{ fontFamily: 'system-ui', padding: '2rem' }}>
        <a href={`${base}/en`}>English</a> · <a href={`${base}/pt`}>Português</a>
      </p>
    </>
  );
}
