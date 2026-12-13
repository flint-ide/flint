# Minimal org.freedesktop.Notifications server: prints each Notify call (proves delivery).
import gi
gi.require_version('Gio','2.0')
from gi.repository import Gio, GLib
XML = """<node><interface name='org.freedesktop.Notifications'>
<method name='Notify'><arg type='s' direction='in'/><arg type='u' direction='in'/><arg type='s' direction='in'/><arg type='s' direction='in'/><arg type='s' direction='in'/><arg type='as' direction='in'/><arg type='a{sv}' direction='in'/><arg type='i' direction='in'/><arg type='u' direction='out'/></method>
<method name='GetCapabilities'><arg type='as' direction='out'/></method>
<method name='CloseNotification'><arg type='u' direction='in'/></method>
<method name='GetServerInformation'><arg type='s' direction='out'/><arg type='s' direction='out'/><arg type='s' direction='out'/><arg type='s' direction='out'/></method>
</interface></node>"""
def call(conn, sender, path, iface, method, params, inv):
    if method == 'Notify':
        a = params.unpack(); print("NOTIFYD got Notify app=%r summary=%r body=%r" % (a[0], a[3], a[4]), flush=True)
        inv.return_value(GLib.Variant('(u)', (1,)))
    elif method == 'GetCapabilities': inv.return_value(GLib.Variant('(as)', (['body'],)))
    elif method == 'GetServerInformation': inv.return_value(GLib.Variant('(ssss)', ('t','t','1','1.2')))
    else: inv.return_value(None)
def acquired(conn, name):
    conn.register_object('/org/freedesktop/Notifications', Gio.DBusNodeInfo.new_for_xml(XML).interfaces[0], call, None, None)
Gio.bus_own_name(Gio.BusType.SESSION, 'org.freedesktop.Notifications', Gio.BusNameOwnerFlags.NONE, acquired, None, None)
GLib.MainLoop().run()
