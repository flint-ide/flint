import gi
gi.require_version('Gtk','4.0'); gi.require_version('WebKit','6.0')
from gi.repository import Gtk, WebKit, GLib
HTML = """<html><body><h1>Explorer</h1><button>Open folder</button>
<input placeholder="Search files" aria-label="Search files"><label><input type=checkbox> Match case</label>
<ul role=tree aria-label=files><li role=treeitem aria-expanded=false>src</li><li role=treeitem>docs</li></ul></body></html>"""
def act(app):
    w = Gtk.ApplicationWindow(application=app); w.set_default_size(500,500)
    v = WebKit.WebView(); v.load_html(HTML, None); w.set_child(v); w.present()
app = Gtk.Application(application_id='x.y.wk'); app.connect('activate', act); app.run([])
