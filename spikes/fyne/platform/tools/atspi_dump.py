import pyatspi, sys
def walk(n, d=0, out=None):
    try:
        print("  "*d + f"{n.getRoleName()!r} name={n.name!r} children={n.childCount}")
        if d < 8:
            for i in range(n.childCount):
                walk(n.getChildAtIndex(i), d+1)
    except Exception as e:
        print("  "*d + "ERR", e)
reg = pyatspi.Registry
desk = reg.getDesktop(0)
print("applications on the a11y bus:", desk.childCount)
for i in range(desk.childCount):
    app = desk.getChildAtIndex(i)
    print("APP", app.name, "children", app.childCount)
    walk(app, 1)
