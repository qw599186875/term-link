package app

import (
	"termlink/backend/model"
	"termlink/backend/sqlx"
)

func (a *App) sqlManager() (*sqlx.Manager, error) {
	if a.sql == nil {
		return nil, errNoService
	}
	return a.sql, nil
}

func (a *App) sqlConn(connectionID string) (*sqlx.Conn, error) {
	mgr, err := a.sqlManager()
	if err != nil {
		return nil, err
	}
	return mgr.Conn(connectionID)
}

func toSqlxConfig(req model.SqlConnectRequest) sqlx.ConnectConfig {
	return sqlx.ConnectConfig{
		Protocol:    req.Protocol,
		Host:        req.Host,
		Port:        req.Port,
		Username:    req.Username,
		Password:    req.Password,
		Extra:       req.Extra,
		Secrets:     req.ExtraSecrets,
		TimeoutSecs: req.TimeoutSecs,
	}
}

// SqlConnect 按会话配置建立数据库连接(后端解析凭据, 前端不传明文密码)。
func (a *App) SqlConnect(connectionID string, sessionID string) error {
	mgr, err := a.sqlManager()
	if err != nil {
		return err
	}
	conn, err := a.resolveSessionConn(sessionID)
	if err != nil {
		return err
	}
	return mgr.Connect(connectionID, sqlx.ConnectConfig{
		Protocol: conn.Protocol,
		Host:     conn.Host,
		Port:     conn.Port,
		Username: conn.Username,
		Password: conn.Password,
		Extra:    conn.Extra,
		Secrets:  conn.Secrets,
	})
}

// SqlDisconnect 断开数据库连接。
func (a *App) SqlDisconnect(connectionID string) error {
	mgr, err := a.sqlManager()
	if err != nil {
		return err
	}
	return mgr.Disconnect(connectionID)
}

// SqlTestConnection 测试数据库连接(使用表单草稿, 不注册连接)。
func (a *App) SqlTestConnection(req model.SqlConnectRequest) (*model.SqlTestResult, error) {
	mgr, err := a.sqlManager()
	if err != nil {
		return nil, err
	}
	return mgr.Test(toSqlxConfig(req)), nil
}

// SqlListDatabases 列出数据库。
func (a *App) SqlListDatabases(connectionID string) ([]model.SqlDatabase, error) {
	c, err := a.sqlConn(connectionID)
	if err != nil {
		return nil, err
	}
	return c.ListDatabases()
}

// SqlListSchemas 列出数据库下的模式。
func (a *App) SqlListSchemas(connectionID string, database string) ([]model.SqlSchema, error) {
	c, err := a.sqlConn(connectionID)
	if err != nil {
		return nil, err
	}
	return c.ListSchemas(database)
}

// SqlListObjects 列出模式下的对象(表/视图/函数/存储过程/触发器/事件)。
func (a *App) SqlListObjects(connectionID string, database string, schema string, objectType string) (model.SqlObjectList, error) {
	c, err := a.sqlConn(connectionID)
	if err != nil {
		return model.SqlObjectList{}, err
	}
	return c.ListObjects(database, schema, objectType)
}

// SqlGetTableMeta 获取表结构详情(列/主键/索引/触发器/DDL)。
func (a *App) SqlGetTableMeta(connectionID string, database string, schema string, table string) (model.SqlTableMeta, error) {
	c, err := a.sqlConn(connectionID)
	if err != nil {
		return model.SqlTableMeta{}, err
	}
	return c.GetTableMeta(database, schema, table)
}

// SqlGetObjectDefinition 获取视图/函数/存储过程/触发器/事件定义。
func (a *App) SqlGetObjectDefinition(connectionID string, database string, schema string, objectType string, name string) (model.SqlObjectDefinition, error) {
	c, err := a.sqlConn(connectionID)
	if err != nil {
		return model.SqlObjectDefinition{}, err
	}
	return c.GetObjectDefinition(database, schema, objectType, name)
}

// SqlQuery 执行 SQL(写/DDL 未确认时返回 NeedsConfirm 与预览)。
func (a *App) SqlQuery(connectionID string, req model.SqlQueryRequest) (*model.SqlQueryResult, error) {
	c, err := a.sqlConn(connectionID)
	if err != nil {
		return nil, err
	}
	return c.ExecuteQuery(req)
}

// SqlCancelQuery 取消当前执行中的查询。
func (a *App) SqlCancelQuery(connectionID string) error {
	c, err := a.sqlConn(connectionID)
	if err != nil {
		return err
	}
	c.CancelQuery()
	return nil
}

// SqlTableBrowse 分页浏览表数据。
func (a *App) SqlTableBrowse(connectionID string, req model.SqlTableDataRequest) (*model.SqlTableDataResult, error) {
	c, err := a.sqlConn(connectionID)
	if err != nil {
		return nil, err
	}
	return c.TableBrowse(req)
}

// SqlPreviewTableChanges 预览表格可视化编辑将执行的 SQL(不落库)。
func (a *App) SqlPreviewTableChanges(connectionID string, req model.SqlTableChangeRequest) (*model.SqlTableChangeResult, error) {
	c, err := a.sqlConn(connectionID)
	if err != nil {
		return nil, err
	}
	return c.PreviewTableChanges(req)
}

// SqlApplyTableChanges 应用表格可视化编辑(事务内执行, 影响行数不符回滚)。
func (a *App) SqlApplyTableChanges(connectionID string, req model.SqlTableChangeRequest) (*model.SqlTableChangeResult, error) {
	c, err := a.sqlConn(connectionID)
	if err != nil {
		return nil, err
	}
	return c.ApplyTableChanges(req)
}
