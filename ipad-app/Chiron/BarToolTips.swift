import SwiftUI
import UIKit

extension View {
    /// A toolbar control's tooltip on the Mac. `.help` alone reaches
    /// controls in a view but not toolbar items: SwiftUI makes those bar
    /// button items, which have no tooltip of their own. The text goes on
    /// as the accessibility hint too, which `BarToolTips` reads off the
    /// control the bar draws.
    func barHelp(_ text: String) -> some View {
        help(text).accessibilityHint(text)
    }
}

#if targetEnvironment(macCatalyst)
/// Tooltips for the controls a navigation bar or toolbar draws for its
/// items. The bar makes and remakes those controls as items change, so
/// the windows are swept now and then and any bar control without the
/// right tooltip is given it: its accessibility hint, or its label.
@MainActor
enum BarToolTips {
    private static var timer: Timer?

    static func start() {
        guard timer == nil else { return }
        timer = Timer.scheduledTimer(withTimeInterval: 1, repeats: true) { _ in
            MainActor.assumeIsolated { sweep() }
        }
    }

    static func sweep() {
        for scene in UIApplication.shared.connectedScenes {
            guard let ws = scene as? UIWindowScene else { continue }
            for w in ws.windows { visit(w, inBar: false) }
        }
    }

    private static func visit(_ v: UIView, inBar: Bool) {
        let bar = inBar || v is UINavigationBar || v is UIToolbar
        if bar, let c = v as? UIControl, let tip = tip(for: c), c.toolTip != tip {
            c.toolTip = tip
        }
        for sub in v.subviews { visit(sub, inBar: bar) }
    }

    /// What a bar control says it does: the hint `barHelp` set, else its
    /// label. A control with neither (a spacer, the title) gets none.
    static func tip(for c: UIControl) -> String? {
        if let h = c.accessibilityHint, !h.isEmpty { return h }
        if let l = c.accessibilityLabel, !l.isEmpty { return l }
        return nil
    }
}
#endif
