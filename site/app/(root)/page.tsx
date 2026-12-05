// "/" picks a language from the browser. The site is static, so there is no
// server to read Accept-Language: a script redirects, links cover no-JS.
const pick = `location.replace((navigator.language || '').toLowerCase().startsWith('pt') ? '/pt' : '/en')`;

export default function Root() {
  return (
    <>
      <script dangerouslySetInnerHTML={{ __html: pick }} />
      <p style={{ fontFamily: 'system-ui', padding: '2rem' }}>
        <a href="/pt">Português</a> · <a href="/en">English</a>
      </p>
    </>
  );
}
