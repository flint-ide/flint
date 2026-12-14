package scratch

// FileType is a type a scratch file can have (lib/scratchTypes.ts): each
// is a real file with that extension, so the editor's language support and
// tools such as the HTTP client work in it.
type FileType struct {
	ID, Label string
	// FileName is the name a new scratch gets (numbered by Go when taken).
	FileName string
	// Template is the starting content and Line the 1-based line the cursor
	// lands on.
	Template string
	Line     int
	// Keywords are search words beyond the label.
	Keywords string
}

// httpTemplate is lib/httpFiles.ts HTTP_FILE_TEMPLATE; modEnter stands for
// Mod+Enter as the platform writes it.
const modEnter = "\x00Mod+Enter\x00"

const httpTemplate = `# Requests to your API. Put the cursor in a request and press ` + modEnter + ` (or click ▶) to send it.
# Variables: @name = value here, or per environment in http-client.env.json next to this file
# (secrets in http-client.private.env.json, which belongs in .gitignore).
@baseUrl = http://localhost:8080

### Health check
GET {{baseUrl}}/health
Accept: application/json

### Create an item
POST {{baseUrl}}/items
Content-Type: application/json

{
  "id": "{{$uuid}}",
  "createdAt": {{$timestamp}}
}
`

// FileTypes is SCRATCH_FILE_TYPES, in its order. The HTTP request's
// Template holds a placeholder for its key (see httpTemplate): use
// (*Area).Template.
var FileTypes = []FileType{
	{ID: "http", Label: "HTTP Request", FileName: "requests.http", Template: httpTemplate, Line: 7, Keywords: "rest api curl client"},
	{ID: "json", Label: "JSON", FileName: "scratch.json", Template: "{\n  \n}\n", Line: 2},
	{ID: "yaml", Label: "YAML", FileName: "scratch.yaml", Keywords: "yml k8s"},
	{ID: "go", Label: "Go", FileName: "scratch.go", Template: "package main\n\nfunc main() {\n\t\n}\n", Line: 4, Keywords: "golang"},
	{ID: "ts", Label: "TypeScript", FileName: "scratch.ts"},
	{ID: "js", Label: "JavaScript", FileName: "scratch.js", Keywords: "node"},
	{ID: "py", Label: "Python", FileName: "scratch.py"},
	{ID: "sh", Label: "Shell Script", FileName: "scratch.sh", Template: "#!/bin/sh\n\n", Line: 3, Keywords: "bash zsh"},
	{ID: "sql", Label: "SQL File", FileName: "scratch.sql", Keywords: "query (not a console)"},
	{ID: "md", Label: "Markdown File", FileName: "scratch.md"},
	{ID: "html", Label: "HTML", FileName: "scratch.html"},
	{ID: "css", Label: "CSS", FileName: "scratch.css"},
	{ID: "xml", Label: "XML", FileName: "scratch.xml"},
	{ID: "toml", Label: "TOML", FileName: "scratch.toml"},
	{ID: "rs", Label: "Rust", FileName: "scratch.rs"},
	{ID: "java", Label: "Java", FileName: "Scratch.java"},
	{ID: "txt", Label: "Plain Text File", FileName: "scratch.txt"},
}

// FileTypeByID is scratchFileType.
func FileTypeByID(id string) (FileType, bool) {
	for _, t := range FileTypes {
		if t.ID == id {
			return t, true
		}
	}
	return FileType{}, false
}
