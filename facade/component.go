// Package cherryFacade defines the core interfaces for the Cherry framework.
//
// This file defines the component system:
//   - IComponent: runtime handle of a registered component (identity + app access)
//   - IComponentHandler: lifecycle callbacks implemented by components, driven by
//     the Application: SetApp → Init → OnAfterInit → OnRunning (startup),
//     OnBeforeStop → OnStop (shutdown)
//   - Component: embeddable base with no-op lifecycle stubs
package cherryFacade

type (
	// IComponent is the runtime handle of a registered component: identity and
	// application access only. Lifecycle hooks are not exposed here; they are
	// driven by the Application through IComponentHandler.
	IComponent interface {
		Name() string      // unique name within the Application
		App() IApplication // the owning Application
	}

	// IComponentHandler defines the user-implemented lifecycle callbacks that
	// the Application drives. Register components with Register(...IComponentHandler).
	// Hook execution order is composed by the Application: custom components run
	// in registration order; built-in components are ordered by the AppBuilder.
	//
	// Startup: SetApp(app) → Init() → OnAfterInit() → OnRunning()
	// Shutdown: OnBeforeStop() → OnStop()
	IComponentHandler interface {
		IComponent
		SetApp(app IApplication) // receive the owning Application reference
		Init()                   // initialise internal state
		OnAfterInit()            // called after ALL components have been Init'd
		OnRunning()              // called once after the application reaches running state
		OnBeforeStop()           // called before shutdown begins
		OnStop()                 // release resources
	}
)

// ComponentBase is an embeddable base that provides no-op lifecycle methods.
// Embed this in your component struct to satisfy IComponentHandler without
// implementing every hook.
type ComponentBase struct {
	app IApplication
}

// Name returns the component's unique name. Business components must override
// it; the base implementation panics on purpose.
func (*ComponentBase) Name() string {
	panic("Name is not implemented")
}

// App returns the Application this component is registered with.
// Available after SetApp() is called during startup.
func (p *ComponentBase) App() IApplication {
	return p.app
}

// SetApp stores the Application reference. Called by the framework once
// before Init(), in registration order.
func (p *ComponentBase) SetApp(app IApplication) {
	p.app = app
}

// Init is called after SetApp(), before any other component is initialized.
// Override to allocate resources that other components may depend on.
func (*ComponentBase) Init() {
}

// OnAfterInit is called after ALL components have been Init'd.
// Override to access other custom components via p.App().Find(...).
func (*ComponentBase) OnAfterInit() {
}

// OnRunning is called once after the application reaches running state, i.e.
// after every component's Init/OnAfterInit and the frontend parser load. It runs
// on the main goroutine in registration order; implementations should not block
// for long (start goroutines/timers instead).
func (*ComponentBase) OnRunning() {
}

// OnBeforeStop is called before shutdown begins.
// Override to close connections or flush pending writes.
func (*ComponentBase) OnBeforeStop() {
}

// OnStop is the final shutdown hook. Called after all components'
// OnBeforeStop have run. Override to release resources.
func (*ComponentBase) OnStop() {
}
