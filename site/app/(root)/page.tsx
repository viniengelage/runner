// "/" goes to the English docs; Portuguese is one click away in the language
// menu. The site is static, so a script redirects and the links cover no-JS.
const go = `location.replace('/en')`;

export default function Root() {
  return (
    <>
      <script dangerouslySetInnerHTML={{ __html: go }} />
      <p style={{ fontFamily: 'system-ui', padding: '2rem' }}>
        <a href="/en">English</a> · <a href="/pt">Português</a>
      </p>
    </>
  );
}
